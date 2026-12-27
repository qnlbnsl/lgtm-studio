package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/localmodel"
	"google.golang.org/protobuf/proto"
)

const (
	openCodeHarness = "opencode"
	openCodeVersion = "1.19.6"
	openCodeAddress = "opencode-url"
)

var openCodeProfile = &harnessProfile{
	name:          openCodeHarness,
	steering:      true,
	searchPath:    true,
	promptRole:    true,
	levelModes:    [5]string{"plan", "build", "build", "build", "build"},
	sessionParams: openCodeSessionParams,
	resolver:      func(r *Runner) func(context.Context, bool) (adapterLaunch, error) { return r.openCode },
}

func openCodePin(p adapterPlatform) (adapterPart, bool) {
	const asset = "opencode-linux-x64-" + openCodeVersion + ".tgz"
	part := adapterPart{Version: openCodeVersion, Asset: asset, URL: "https://registry.npmjs.org/opencode-linux-x64/-/" + asset, Member: "package/bin/opencode", Stored: "opencode", MemberSize: 215845040}
	hex.Decode(part.ArchiveSHA256[:], []byte("378f7ba827c63e61390e35b9b26336c56b202bfe71a531cd10b488da771321ff"))
	hex.Decode(part.MemberSHA256[:], []byte("aab0a58cd7fc5a1f17495b76c08e79989d331653d8b63156aca2f6e9e36d1173"))
	return part, p.OS == "linux" && p.Arch == "amd64" && p.GNU
}

const openCodeSearch = "opencode-ripgrep"

func openCodeRGPin() adapterPart {
	part := adapterPart{Version: "1.18.0", Asset: "vscode-ripgrep-linux-x64-1.18.0.tgz", URL: "https://registry.npmjs.org/@vscode/ripgrep-linux-x64/-/ripgrep-linux-x64-1.18.0.tgz", Member: "package/bin/rg", Stored: codexRipgrepName, MemberSize: 5728032}
	hex.Decode(part.ArchiveSHA256[:], []byte("8cc06e25e29f9c258ee9a09eecd7707c1ea2e99d9e76151e53dbe39f8d6b4a09"))
	hex.Decode(part.MemberSHA256[:], []byte("193906679498de4d939345b937fa24e0e69a03c244bd70c859f5e41232713f21"))
	return part
}

func newOpenCodeResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	part, supported := openCodePin(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	program := newStandaloneResolver(root, part, supported, hooks, openCodeHarness, []string{"acp"})
	search := newStandaloneResolver(filepath.Join(filepath.Dir(root), openCodeSearch), openCodeRGPin(), supported, hooks, openCodeHarness, nil)
	return func(ctx context.Context, install bool) (adapterLaunch, error) {
		launch, err := program(ctx, install)
		if err != nil {
			return adapterLaunch{}, err
		}
		rg, err := search(ctx, install)
		if err != nil {
			return adapterLaunch{}, err
		}
		launch.Members[rg.Program] = rg.Members[rg.Program]
		launch.Identities[rg.Program] = rg.Identities[rg.Program]
		launch.CodexSearchPath = filepath.Dir(rg.Program)
		return launch, nil
	}
}

func openCodeSessionParams(s *acpSession, dir string) map[string]any {
	params := map[string]any{"cwd": dir, "mcpServers": []any{}}
	if t := s.setup.Tools; t != nil {
		params["mcpServers"] = []any{map[string]any{"name": toolsServerName, "command": t.Command, "args": t.Args, "env": []map[string]string{{"name": toolsTicketVariable, "value": t.Ticket}}}}
	}
	return params
}

// The provider prefix binds saved assignments to this endpoint. Changing the
// machine's profile cannot silently send an existing conversation elsewhere.
type localProvider struct {
	failure             webv1.LocalModelFailure
	denials             *localDenials
	base, prefix, token string
	models              []string
	windows             map[string]uint32
}

var localID = regexp.MustCompile(`^[a-zA-Z0-9/@][a-zA-Z0-9@ ._:/-]{0,100}$`)
var localUnavailable = acpDiagnostic{acpSetupFailed, "The selected local model is unavailable. Check the OpenCode model server on this runner."}
var modelClient = &http.Client{
	Transport:     &http.Transport{DialContext: dialPrivate, ResponseHeaderTimeout: 20 * time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var publicAddress = acpDiagnostic{acpSetupFailed, "The local model name resolves to a non-private address."}
var unresolvedLocal = acpDiagnostic{acpSetupFailed, "The runner could not resolve the .local name. Release builds do not use multicast DNS."}

func localDialFailure(err error) webv1.LocalModelFailure {
	switch {
	case errors.Is(err, publicAddress):
		return webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_PUBLIC_ADDRESS
	case errors.Is(err, unresolvedLocal):
		return webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_LOCAL_NAME
	default:
		return webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_UNREACHABLE
	}
}

func checkLocalAnswers(host string, ips []netip.Addr) error {
	if len(ips) == 0 {
		if strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), ".local") {
			return unresolvedLocal
		}
		return localUnavailable
	}
	for _, ip := range ips {
		if !localmodel.Private(ip) {
			return publicAddress
		}
	}
	return nil
}

// Validate every answer and dial only the numeric address we checked.
// Neither environment proxies nor a second lookup can change the target.
func dialPrivate(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, localUnavailable
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		ips = nil
	}
	if err := checkLocalAnswers(host, ips); err != nil {
		return nil, err
	}
	for _, ip := range ips {
		conn, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
	}
	return nil, localUnavailable
}

func (p localProvider) request(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, body)
	if err != nil {
		return nil, err
	}
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return modelClient.Do(req)
}

type localCredential struct{ Base, Key string }

type localKeySource interface {
	LocalModelKey(context.Context, string) (string, error)
}

func fetchLocalCredential(ctx context.Context, state string, source SignInFetcher) (localCredential, error) {
	data, err := readPrivateFile(filepath.Join(state, openCodeAddress), 512)
	keys, ok := source.(localKeySource)
	if !ok || err != nil || !localmodel.ValidURL(string(data)) {
		return localCredential{}, localUnavailable
	}
	base := strings.TrimSuffix(string(data), "/")
	key, err := keys.LocalModelKey(ctx, base)
	if err != nil || key != "" && !validClaudeToken(key) {
		return localCredential{}, localUnavailable
	}
	return localCredential{base, key}, nil
}

func localModels(ctx context.Context, state string, credential localCredential) (localProvider, error) {
	data, err := readPrivateFile(filepath.Join(state, openCodeAddress), 512)
	if err != nil || !localmodel.ValidURL(string(data)) {
		return localProvider{}, localUnavailable
	}
	base := strings.TrimSuffix(string(data), "/")
	hash := sha256.Sum256([]byte(base))
	p := localProvider{windows: map[string]uint32{}, base: base, prefix: fmt.Sprintf("local-%x/", hash[:8])}
	if credential.Base != base {
		return localProvider{}, localUnavailable
	}
	p.token = credential.Key
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := p.request(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return localProvider{failure: localDialFailure(err)}, localUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == 401 || response.StatusCode == 403 {
		return localProvider{failure: webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_AUTHORIZATION}, localUnavailable
	}
	var listing struct {
		Data []struct {
			ID            string
			ContextLength uint32 `json:"context_length"`
			Window        uint32 `json:"context_window"`
			MaxLen        uint32 `json:"max_model_len"`
		}
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil || response.StatusCode != http.StatusOK || len(data) > 1<<20 || json.Unmarshal(data, &listing) != nil {
		return localProvider{failure: webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_MODELS_PATH}, localUnavailable
	}
	for _, m := range listing.Data {
		if localID.MatchString(m.ID) && !slices.Contains(p.models, m.ID) {
			p.models = append(p.models, m.ID)
			for _, n := range []uint32{m.ContextLength, m.Window, m.MaxLen} {
				if n >= 1024 && n <= 10000000 {
					p.windows[m.ID] = n
					break
				}
			}
		}
		if len(p.models) == 256 {
			break
		}
	}
	if len(p.models) == 0 {
		return localProvider{failure: webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_EMPTY}, localUnavailable
	}
	return p, nil
}

func (d *describer) describeOpenCode(ctx context.Context, cmd *linkv1.DescribeHarness) (*linkv1.HarnessDescription, error) {
	if d.resolve == nil || cmd.SignInId != nil || cmd.RegistryId != "" {
		return nil, errGuardAdapter
	}
	launch, err := d.resolve(ctx, cmd.Install)
	if err != nil {
		return nil, err
	}
	if cmd.LocalModelUrl != "" {
		if !cmd.Install || !localmodel.ValidURL(cmd.LocalModelUrl) || writePrivateFile(d.stateDir, openCodeAddress, []byte(cmd.LocalModelUrl)) != nil {
			return nil, acpSetupFailed
		}
	}
	desc := &linkv1.HarnessDescription{AdapterVersion: launch.Version, Levels: openCodeProfile.offeredLevels(), Modes: []*linkv1.HarnessOption{{Id: "plan", Label: "Plan"}, {Id: "build", Label: "Build"}}}
	credential, err := fetchLocalCredential(ctx, d.stateDir, d.signIns)
	var p localProvider
	if err == nil {
		p, err = localModels(ctx, d.stateDir, credential)
	}
	if err == nil {
		for _, id := range p.models {
			if d.filter.SafeKey == nil || !d.filter.SafeKey(id) || !d.filter.SafeKey(p.prefix+id) {
				continue
			}
			if !appendDescriptionModel(desc, &linkv1.HarnessOption{Id: p.prefix + id, Label: id}, nil) {
				desc.Cut = true
				break
			}
			m := desc.Models[len(desc.Models)-1]
			m.ModelProvider = proto.String("local")
			if proto.Size(desc) > harnessDescriptionLimit-2 {
				desc.Models = desc.Models[:len(desc.Models)-1]
				desc.Cut = true
				break
			}
		}
	}
	desc.SignedIn = len(desc.Models) > 0
	if !desc.SignedIn {
		desc.LocalModelFailure = p.failure
		if err == nil {
			desc.LocalModelFailure = webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_EMPTY
		}
		if desc.LocalModelFailure == 0 {
			desc.LocalModelFailure = webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_UNREACHABLE
		}
	}
	if write, _ := ctx.Value(installOutputKey{}).(func([]byte)); cmd.Install && write != nil {
		if desc.SignedIn {
			write([]byte("Local models available.\n"))
		} else if desc.LocalModelFailure == webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_PUBLIC_ADDRESS {
			write([]byte(publicAddress.message + "\n"))
		} else if desc.LocalModelFailure == webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_LOCAL_NAME {
			write([]byte(unresolvedLocal.message + "\n"))
		} else {
			write([]byte("The local model server is unavailable or returned no usable models.\n"))
		}
	}
	return desc, nil
}
