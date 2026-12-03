package a

import (
	"fmt"
	"os"
	"testing"
)

func TestPass(t *testing.T) {
	if Word() != "word" {
		t.Fatal("wrong word")
	}
}

func TestFail(t *testing.T) { t.Fatal("this test fails on purpose") }

func TestSkip(t *testing.T) { t.Skip("skipped on purpose") }

func TestHome(t *testing.T) {
	if os.Getenv("LGTM_TOKEN") != "" {
		t.Fatal("the test saw LGTM_TOKEN")
	}
}

func ExampleWord() {
	fmt.Println(Word())
	// Output: word
}

func BenchmarkWord(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Word()
	}
}
