// Package voice connects Studio's signed-in website to built-in voice providers.
package voice

import (
	"errors"
	"slices"

	voicev1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

type packet map[string]any

// A codec only translates events. It never receives the provider key, the
// website cookie or the database. One instance serves one speaker connection.
type codec interface {
	hello(*voicev1.HostFrame, []string) *voicev1.ProviderFrame
	encode(*voicev1.HostFrame) ([]packet, error)
	decode([]byte) ([]*voicev1.ProviderFrame, error)
}

// Both in-process providers advertise the voices in their shipped manifest.
// This handshake is local. It sends no audio or lead data over the network.
func builtInOffer(f *voicev1.HostFrame, names []string, named, delegated bool) *voicev1.ProviderFrame {
	offer := &voicev1.Capabilities{Version: 1, SampleRatesHz: []uint32{24000}, Interruptions: true, ToolCalls: named, Delegations: delegated}
	for _, name := range names {
		offer.Voices = append(offer.Voices, &voicev1.Voice{Id: name, Name: name})
	}
	return &voicev1.ProviderFrame{CallId: f.CallId, Generation: f.Generation, Payload: &voicev1.ProviderFrame_Capabilities{Capabilities: offer}}
}

func (c *call) negotiate() error {
	hello := &voicev1.Hello{Version: 1, SampleRatesHz: []uint32{24000}}
	request := &voicev1.HostFrame{CallId: c.id, Generation: 1, Payload: &voicev1.HostFrame_Hello{Hello: hello}}
	reply := c.codec.hello(request, c.voices)
	offer := reply.GetCapabilities()
	if reply.GetCallId() != c.id || reply.GetGeneration() != request.Generation || offer.GetVersion() != hello.Version ||
		!slices.Contains(offer.SampleRatesHz, uint32(24000)) || !offer.Interruptions ||
		(!offer.ToolCalls && !offer.Delegations) || c.voice == "" ||
		!slices.ContainsFunc(offer.Voices, func(v *voicev1.Voice) bool { return v.GetId() == c.voice }) {
		return errors.New("incompatible voice provider")
	}
	c.capabilities = offer
	return nil
}
