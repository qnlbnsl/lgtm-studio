package screen

import (
	"reflect"
	"testing"
)

func TestScreenDrawsTerminalUpdates(t *testing.T) {
	t.Parallel()
	s := New(8, 4)
	for _, piece := range []string{"one\r\ntwo\r\nthree", "\x1b[2;2H\x1b[KX", "\x1b[3;1H界", "e\xcc", "\x81",
		"\x1b]2;screen", " title\x1b", "\\", "\x1b[?1049h\x1b[2Jalternate", "\x1b[?1049l"} {
		s.Feed([]byte(piece))
	}
	if got, want := s.Lines(4), []string{"one", "tX", "界éee", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
	if s.Title() != "screen title" {
		t.Fatalf("title = %q", s.Title())
	}
	s.Feed([]byte("\x1b[2;3r\x1b[3;1H\x1bDlast"))
	if got, want := s.Lines(4), []string{"one", "界éee", "last", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines after scroll = %q, want %q", got, want)
	}
}

func TestScreenReplayRestoresBothBuffersBeforeLiveBytes(t *testing.T) {
	t.Parallel()
	s := New(12, 4)
	s.Feed([]byte("\x1b]0;session\a\x1b[2;3Hnormal\x1b[?1049h\x1b[3;3H界live\x1b[?25l"))
	page := New(12, 4)
	page.Feed(s.Replay())
	if got, want := page.Lines(4), s.Lines(4); !reflect.DeepEqual(got, want) || page.Title() != s.Title() {
		t.Fatalf("replay = %q title %q, want %q title %q", got, page.Title(), want, s.Title())
	}
	for _, next := range []string{"!\x1b[?1049l?", "\x1b[?2004h\x1b[1;1Hlive"} {
		s.Feed([]byte(next))
		page.Feed([]byte(next))
		if got, want := page.Lines(4), s.Lines(4); !reflect.DeepEqual(got, want) {
			t.Fatalf("after %q replay = %q, want %q", next, got, want)
		}
	}
}

func TestScreenResizeAndWideOverwrite(t *testing.T) {
	t.Parallel()
	s := New(5, 3)
	s.Feed([]byte("界西\x1b[1;2Hx\x1b[2;1Hlast"))
	s.Resize(3, 2)
	if got, want := s.Lines(2), []string{" x", "las"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}
