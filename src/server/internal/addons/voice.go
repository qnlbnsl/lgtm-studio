package addons

import (
	"context"
	"slices"
	"strconv"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// Only shipped voice add-ons can use the server's provider credentials.
var voiceProviders = []struct {
	id, name, vendor, host string
	names                  []string
}{
	{"studio-chatgpt-voice", "GPT Live", "OpenAI", "api.openai.com", []string{"marin", "cedar", "coral", "ash", "ballad", "alloy", "sage"}},
	{"studio-grok-voice", "Grok Voice", "xAI", "api.grok.com", []string{"eve", "leo", "ara", "rex", "iris", "atlas", "luna"}},
}

func voiceAddons() []*web.Addon {
	var result []*web.Addon
	for _, p := range voiceProviders {
		m := &web.Manifest{
			Schema: 1, Id: p.id, Name: p.name, Kind: "voice", Version: "1.0.0",
			By: "LGTM Studio", Line: "Talk to a lead and hear its answers.", Studio: ">=0.1.0",
			May:      []string{"microphone", "conversation.read", "agents.message"},
			Network:  []*web.AddonNetwork{{Host: p.host, To: p.vendor, Sends: "Call audio, transcripts, authorized agent messages and work status"}},
			Key:      &web.ManifestKey{Label: p.vendor + " API key", Vendor: p.vendor, Pattern: proto.String(`^\S+$`)},
			Run:      &web.AddonRun{Where: "server"},
			Provides: &web.AddonContributions{Composer: []*web.ComposerContribution{{Id: "talk", Does: "talk", Speaks: true, Voices: slices.Clone(p.names)}}},
		}
		result = append(result, &web.Addon{Id: p.id, Manifest: m, Shipped: true, Listed: true})
	}
	return result
}

// VoiceNames returns the stable selection order, with Studio's default first.
func VoiceNames(provider string) []string {
	for _, p := range voiceProviders {
		if p.id == provider {
			return slices.Clone(p.names)
		}
	}
	return nil
}

// The choices and the next position at each level are saved together in the
// owner's private add-on state. The epoch retires calls across an off/on cycle.
type voiceChoices struct {
	Saved map[string]string
	Next  map[string]uint64
	Epoch uint64
}

func (d *state) voiceChoices(provider string) *voiceChoices {
	if d.Voices == nil {
		d.Voices = map[string]*voiceChoices{}
	}
	if d.Voices[provider] == nil {
		d.Voices[provider] = &voiceChoices{}
	}
	return d.Voices[provider]
}

func (v *voiceChoices) choose(names []string, level, identity, requested, previous string) (string, error) {
	switch level {
	case "studio":
		identity = ""
	case "repository", "project", "team":
		if identity == "" {
			return "", bad("Select a lead.")
		}
	default:
		return "", bad("Unknown lead level.")
	}
	if len(names) == 0 {
		return "", refused("No voices are available.")
	}
	if requested != "" && !slices.Contains(names, requested) {
		return "", bad("Choose an available voice.")
	}
	if v.Saved == nil {
		v.Saved = map[string]string{}
	}
	if v.Next == nil {
		v.Next = map[string]uint64{}
	}
	studio := v.Saved["studio/"]
	if !slices.Contains(names, studio) {
		studio = names[0]
	}
	pool := names
	if level != "studio" && len(names) > 1 {
		pool = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == studio })
	}
	id := level + "/" + identity
	voice := v.Saved[id]
	if requested != "" {
		voice = requested
	} else if !slices.Contains(names, voice) {
		voice = studio
		if level != "studio" {
			next := v.Next[level]
			voice = pool[next%uint64(len(pool))]
			v.Next[level] = (next + 1) % uint64(len(pool))
		}
	}
	v.Saved[id] = voice
	// A handoff should be audible without changing the saved assignment.
	if voice == previous && len(names) > 1 {
		if len(pool) == 1 {
			pool = names
		}
		return pool[(slices.Index(pool, voice)+1)%len(pool)], nil
	}
	return voice, nil
}

func (d *state) voiceRevision(provider string) string {
	a := d.find(provider)
	if !a.GetShipped() || a.Manifest.Kind != "voice" || a.GetInstalled().GetEffective() != "on" || d.Keys[provider] == "" {
		return ""
	}
	var epoch uint64
	if choices := d.Voices[provider]; choices != nil {
		epoch = choices.Epoch
	}
	return hash([]byte(d.Keys[provider] + ":" + strconv.FormatUint(epoch, 10)))
}

// VoiceSession runs after the caller authorizes and resolves the lead. Keep the
// returned key and revision inside the server. The vault read is outside the
// writer lock, so the transaction must verify that the grant is still current.
func (s *Service) VoiceSession(ctx context.Context, provider, level, identity, requested, previous string) (voice, key, revision string, err error) {
	names := VoiceNames(provider)
	if len(names) == 0 {
		return "", "", "", bad("Unknown voice provider.")
	}
	d, err := s.snapshot(ctx)
	if err != nil {
		return "", "", "", err
	}
	revision = d.voiceRevision(provider)
	if revision == "" || s.secrets == nil {
		return "", "", "", refused("Enable the voice add-on and save its key first.")
	}
	raw, ok, err := s.secrets.ReadSecret(ctx, d.Keys[provider])
	defer clear(raw)
	if err != nil || !ok || len(raw) == 0 {
		return "", "", "", refused("The voice key is unavailable.")
	}
	err = s.change(ctx, func(current *state) error {
		if current.voiceRevision(provider) != revision {
			return refused("The voice add-on changed. Start the call again.")
		}
		var chooseErr error
		voice, chooseErr = current.voiceChoices(provider).choose(names, level, identity, requested, previous)
		return chooseErr
	})
	if err != nil {
		return "", "", "", err
	}
	return voice, string(raw), revision, nil
}

// VoiceActive fails closed if the call lost access to its provider or key.
func (s *Service) VoiceActive(ctx context.Context, provider, revision string) bool {
	if revision == "" || ctx.Err() != nil {
		return false
	}
	d, err := s.snapshot(ctx)
	return err == nil && d.voiceRevision(provider) == revision
}

// VoiceGuard rechecks a stream on the first frame after any local catalog
// write. The caller also checks the backing store periodically.
func (s *Service) VoiceGuard(provider, revision string) func(context.Context) bool {
	var checked uint64
	var valid bool
	return func(ctx context.Context) bool {
		current := s.changes.Load()
		if current != checked || !valid {
			checked, valid = current, s.VoiceActive(ctx, provider, revision)
		}
		return valid && ctx.Err() == nil
	}
}
