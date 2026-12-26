package szmelcrouter

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func TestProbeOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"status":"ok","version":"x","providers":[{"name":"groq","available":true},{"name":"wrapi","available":true},{"name":"zai","available":false}]}`))
	}))
	defer srv.Close()
	st, err := (&Source{Getenv: func(string) string { return srv.URL + "/v1/" }}).Probe(context.Background())
	if err != nil || st.State != provider.StateOK || st.Kind != provider.KindLocal {
		t.Fatalf("%+v %v", st, err)
	}
	if st.Summary != "2/3 providers available; WrAPI web chats inside (wrapi/auto)" || st.Extra["wrapi"] != true {
		t.Errorf("%q %v", st.Summary, st.Extra)
	}
}

func TestProbeNotRouter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true}`)) // e.g. WrAPI
	}))
	defer srv.Close()
	st, err := (&Source{BaseURL: srv.URL}).Probe(context.Background())
	if err == nil || st.State != provider.StateDown {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestProbeNotRunning(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	st, err := (&Source{BaseURL: "http://" + addr}).Probe(context.Background())
	if err != nil || st.State != provider.StateDown || st.Summary != "not running (szmelc-router serve)" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestURL(t *testing.T) {
	for in, want := range map[string]string{"": DefaultURL, "http://h:1/v1": "http://h:1", "http://h:1/": "http://h:1"} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}
