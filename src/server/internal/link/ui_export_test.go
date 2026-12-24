package link

// Admit the same in-process runner for unary calls without opening a stream.
func (h *Hub) WelcomeForTest(handle *Handle, token string) error {
	return h.beginWelcome(handle, token)
}
