package terminal

import (
	"strings"
	"testing"
	"time"
)

func TestRunEcho(t *testing.T) {
	res := Run("echo pideck-teste", 5*time.Second)
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, output = %q", res.ExitCode, res.Output)
	}
	if !strings.Contains(res.Output, "pideck-teste") {
		t.Fatalf("output = %q, want to contain pideck-teste", res.Output)
	}
}

func TestRunEmpty(t *testing.T) {
	res := Run("", time.Second)
	if res.Output != "" || res.ExitCode != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestLimitedBufferTruncation(t *testing.T) {
	b := &limitedBuffer{}
	chunk := make([]byte, 100*1024)
	for i := 0; i < 4; i++ {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	s := b.String()
	if !strings.Contains(s, "[saída truncada]") {
		t.Fatal("expected truncation marker")
	}
	if len(s) > maxOutput+64 {
		t.Fatalf("buffer too large: %d", len(s))
	}
}
