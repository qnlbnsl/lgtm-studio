package terminal

// RefuseInput drops the keys of every attachment while refuse is true, and takes them again when
// it is false. The keeper's own Write still reaches the program. A change of an interactive agent
// to the ACP mode refuses keys while the keeper waits for the program's idle moment (rule 4 of the
// interactive parity design).
func (h *AgentHost) RefuseInput(refuse bool) {
	h.k.agent.refused.Store(refuse)
}

// InputRefused says whether the keys of attachments are dropped now.
func (h *AgentHost) InputRefused() bool {
	return h.k.agent.refused.Load()
}
