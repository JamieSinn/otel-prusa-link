package config

import "testing"

func TestParseHeaders(t *testing.T) {
	t.Run("empty yields nil", func(t *testing.T) {
		h, err := parseHeaders("   ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if h != nil {
			t.Errorf("got %v, want nil", h)
		}
	})

	t.Run("authorization value with spaces and equals", func(t *testing.T) {
		h, err := parseHeaders("Authorization=Api-Token dt0c01.ABC=123, X-Env = prod ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got, want := h["Authorization"], "Api-Token dt0c01.ABC=123"; got != want {
			t.Errorf("Authorization = %q, want %q", got, want)
		}
		if got, want := h["X-Env"], "prod"; got != want {
			t.Errorf("X-Env = %q, want %q", got, want)
		}
	})

	t.Run("malformed pair errors", func(t *testing.T) {
		if _, err := parseHeaders("Authorization"); err == nil {
			t.Error("expected error for pair without '='")
		}
		if _, err := parseHeaders("=value"); err == nil {
			t.Error("expected error for empty key")
		}
	})
}
