package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLoopNotifierSendsToNtfy(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		got <- msg
	}))
	defer srv.Close()
	t.Setenv("TMUXATLAS_NTFY_URL", srv.URL+"/atlas-test")
	t.Setenv("TMUXATLAS_LOOPS_NOTIFY", "")
	notify := newLoopNotifier(&Options{PublicURL: "https://atlas.example"})
	if notify == nil {
		t.Fatal("ntfy configuré : la notification des boucles doit être active")
	}
	notify("Proposition #3 à décider · 4/5", "demo — Minuteur")
	select {
	case msg := <-got:
		if msg["title"] != "Proposition #3 à décider · 4/5" || msg["message"] != "demo — Minuteur" || msg["topic"] != "atlas-test" {
			t.Fatalf("message ntfy = %v", msg)
		}
		if click, _ := msg["click"].(string); click != "https://atlas.example/loops" {
			t.Fatalf("le clic ouvre la page des boucles : %v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("aucune notification reçue")
	}
}

func TestLoopNotifierCanBeDisabled(t *testing.T) {
	t.Setenv("TMUXATLAS_NTFY_URL", "https://ntfy.example/atlas")
	t.Setenv("TMUXATLAS_LOOPS_NOTIFY", "off")
	if newLoopNotifier(&Options{}) != nil {
		t.Fatal("TMUXATLAS_LOOPS_NOTIFY=off coupe la notification")
	}
	t.Setenv("TMUXATLAS_LOOPS_NOTIFY", "")
	t.Setenv("TMUXATLAS_NTFY_URL", "")
	if newLoopNotifier(&Options{}) != nil {
		t.Fatal("sans canal configuré, rien n’est envoyé")
	}
}
