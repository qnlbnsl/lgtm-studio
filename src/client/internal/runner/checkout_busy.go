package runner

// CheckoutBusy reports locally admitted work, including a turn that has yet to reach the server.
func (g *Generator) CheckoutBusy(path string) bool {
	r := g.current.Load()
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, lead := range r.leads {
		if lead.checkout == nil || lead.checkout.Path != path {
			continue
		}
		turnOpen := lead.turn != nil && !lead.turn.finished && lead.turn.report == nil
		if lead.keeper != nil {
			// A kept agent's turns run in its keeper. This process keeps the start's first turn
			// unfinished, and the keeper link says whether a turn may run.
			turnOpen = lead.keeper.turnOpen
		}
		if lead.preparing || lead.agyRestarting || lead.endReason != 0 || turnOpen {
			return true
		}
	}
	return false
}
