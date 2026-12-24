package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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

func newOpenCodeResolver(ctx context.Context, root string) func(context.Context, bool) (adapterLaunch, error) {
	part, supported := openCodePin(hostAdapterPlatform())
	hooks, _ := ctx.Value(adapterCacheHooksKey{}).(adapterCacheHooks)
	return newStandaloneResolver(root, part, supported, hooks, openCodeHarness, []string{"acp"})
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
	base, prefix, token string
	models              []string
}

var localID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,100}$`)
var localUnavailable = acpDiagnostic{acpSetupFailed, "The selected local model is unavailable. Check the OpenCode model server on this runner."}
var modelClient = &http.Client{
	Transport:     &http.Transport{ResponseHeaderTimeout: 2 * time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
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

func localModels(ctx context.Context, state string) (localProvider, error) {
	data, err := readPrivateFile(filepath.Join(state, openCodeAddress), 512)
	if err != nil || !localmodel.ValidURL(string(data)) {
		return localProvider{}, localUnavailable
	}
	base := strings.TrimSuffix(string(data), "/")
	hash := sha256.Sum256([]byte(base))
	p := localProvider{base: base, prefix: fmt.Sprintf("local-%x/", hash[:8])}
	// A dedicated optional credential never enters a checkout, agent process or link.
	key := filepath.Join(state, "opencode-key")
	if _, err := os.Lstat(key); !os.IsNotExist(err) {
		data, err := readPrivateFile(key, 8192)
		target, token, ok := strings.Cut(strings.TrimSpace(string(data)), "\n")
		if err != nil || !ok || strings.TrimSuffix(target, "/") != base || !validClaudeToken(token) {
			return localProvider{}, localUnavailable
		}
		p.token = token
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := p.request(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return localProvider{}, localUnavailable
	}
	defer response.Body.Close()
	var listing struct{ Data []struct{ ID string } }
	data, err = io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil || response.StatusCode != http.StatusOK || len(data) > 1<<20 || json.Unmarshal(data, &listing) != nil {
		return localProvider{}, localUnavailable
	}
	for _, m := range listing.Data {
		if localID.MatchString(m.ID) && !slices.Contains(p.models, m.ID) {
			p.models = append(p.models, m.ID)
		}
		if len(p.models) == 256 {
			break
		}
	}
	if len(p.models) == 0 {
		return localProvider{}, localUnavailable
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
	p, err := localModels(ctx, d.stateDir)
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
	if write, _ := ctx.Value(installOutputKey{}).(func([]byte)); cmd.Install && write != nil {
		if desc.SignedIn {
			write([]byte("Local models available.\n"))
		} else {
			write([]byte("The local model server is unavailable or returned no usable models.\n"))
		}
	}
	return desc, nil
}
