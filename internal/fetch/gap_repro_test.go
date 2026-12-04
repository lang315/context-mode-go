//go:build repro

package fetch

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReproC5IPs(t *testing.T) {
	for _, s := range []string{"64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::", "100.100.100.200", "198.18.0.1", "240.0.0.1", "fec0::1", "::169.254.169.254", "64:ff9b:1::1", "::ffff:169.254.169.254"} {
		b, _ := ClassifyIP(net.ParseIP(s))
		t.Logf("%-26s blocked=%v", s, b)
		if !b {
			t.Errorf("C5: %s not blocked", s)
		}
	}
}

func TestReproC6UA(t *testing.T) {
	var ua, acc string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua, acc = r.Header.Get("User-Agent"), r.Header.Get("Accept")
		w.WriteHeader(403)
	}))
	defer srv.Close()
	_, err := New(false).Fetch(context.Background(), srv.URL)
	t.Logf("UA=%q Accept=%q err=%v", ua, acc, err)
	if ua == "" || strings.HasPrefix(ua, "Go-http") {
		t.Errorf("C6: default Go UA %q", ua)
	}
}
