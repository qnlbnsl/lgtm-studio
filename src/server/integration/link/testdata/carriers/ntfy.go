// Package carriers provides an HTTP stand-in for ntfy in the paired tests.
package carriers

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync"
)

const (
	InvalidToken     = "The fixture token was rejected."
	TemporaryRefusal = "The fixture carrier is temporarily unavailable."
)

// Post records the JSON message and the carrier's answer to that attempt.
type Post struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Click    string `json:"click"`
	Priority int    `json:"priority"`
	Status   int    `json:"-"`
	Bearer   string `json:"-"`
}

// Ntfy accepts a publish to its root with the configured bearer token.
type Ntfy struct {
	token    string
	mu       sync.Mutex
	refusals map[string]int
	posts    []Post
}

func NewNtfy(token string) *Ntfy {
	return &Ntfy{token: "Bearer " + token, refusals: make(map[string]int)}
}

// Refuse makes the next count authorized attempts for title return Service Unavailable.
func (n *Ntfy) Refuse(title string, count int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.refusals[title] = count
}

// Snapshot returns the attempts so far in the order the carrier received them.
func (n *Ntfy) Snapshot() []Post {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.posts)
}

func (n *Ntfy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var post Post
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&post); err != nil ||
		post.Topic == "" || post.Title == "" || post.Message == "" {
		http.Error(w, "Expected an ntfy publish message.", http.StatusBadRequest)
		return
	}
	post.Bearer = r.Header.Get("Authorization")
	post.Status = http.StatusOK
	var reason string
	n.mu.Lock()
	switch {
	case post.Bearer != n.token:
		post.Status, reason = http.StatusUnauthorized, InvalidToken
	case n.refusals[post.Title] > 0:
		n.refusals[post.Title]--
		post.Status, reason = http.StatusServiceUnavailable, TemporaryRefusal
	}
	n.posts = append(n.posts, post)
	n.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(post.Status)
	if reason != "" {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": reason})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"event": "message", "topic": post.Topic})
}
