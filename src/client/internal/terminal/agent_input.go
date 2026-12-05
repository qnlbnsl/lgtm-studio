package terminal

import "time"

// RefuseInput drops the keys of every attachment while refuse is true, and takes them again when
// it is false. The keeper's own Write still reaches the program. A change of an interactive agent
// to the ACP mode refuses keys while the keeper waits for the program's idle moment (rule 4 of the
// interactive parity design). The gate turns between two writes: once RefuseInput returns, no key
// of an attachment is on its way to the program, and LastInput names the last one that reached it.
func (h *AgentHost) RefuseInput(refuse bool) {
	h.k.agent.inputMu.Lock()
	defer h.k.agent.inputMu.Unlock()
	h.k.agent.refused.Store(refuse)
}

// InputRefused says whether the keys of attachments are dropped now.
func (h *AgentHost) InputRefused() bool {
	return h.k.agent.refused.Load()
}

// LastInput is the time when the keys of an attachment last reached the program, or the zero time.
func (h *AgentHost) LastInput() time.Time {
	if at := h.k.agent.lastInput.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}
