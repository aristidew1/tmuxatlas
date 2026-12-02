package state

import (
	"encoding/json"
	"github.com/LosFurina/tmuxatlas/pkg/tmux"
	"strings"
	"testing"
)

func TestAccountProjectionAfterReassignment(t *testing.T) {
	p := NewProjection()
	key := NewSessionKey("host", "work")
	p.Sessions[key] = Session{Key: key, HostID: "host", Name: "work", Owner: "alice", TmuxID: "secret-id"}
	window := NewWindowKey("host", "work", "@1")
	p.Windows[window] = Window{Key: window, SessionKey: key, Name: "secret-window"}
	pane := NewPaneKey("host", "work", "@1", "%1")
	p.Panes[pane] = Pane{Key: pane, WindowKey: window, CurrentCommand: "secret-command"}
	p.ToolEvents["event"] = ToolEvent{HostID: "host", Session: "work", Message: "secret-event"}
	p.Activity["activity"] = Activity{HostID: "host", Session: "work", Data: map[string]any{"secret": "activity"}}
	p.Hosts[NewHostKey("host")] = Host{ID: "host", DisplayName: "secret-host"}
	check := func(owner string, want bool) {
		t.Helper()
		s := p.Sessions[key]
		s.Owner = tmux.Owner(owner)
		p.Sessions[key] = s
		data, err := json.Marshal(p.ForAccount("alice"))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(string(data), "secret-command")
		if got != want {
			t.Fatalf("owner %q: %s", owner, data)
		}
		if !want && (strings.Contains(string(data), "secret-") || strings.Contains(string(data), "activity\":\"")) {
			t.Fatalf("information leak: %s", data)
		}
	}
	// The owner is a label: changing it never hides a session from an account.
	check("alice", true)
	check("bob", true)
	check("", true)
}

func TestNewAccountSeesOnlyOnlineHostsWithIdentityFields(t *testing.T) {
	p := NewProjection()
	p.Hosts[NewHostKey("online")] = Host{ID: "online", DisplayName: "vps", Online: true, Version: "secret-version"}
	p.Hosts[NewHostKey("offline")] = Host{ID: "offline", DisplayName: "off"}
	view := p.ForAccount("neuf")
	host, visible := view.Hosts[NewHostKey("online")]
	if !visible || host.DisplayName != "vps" || len(view.Hosts) != 1 {
		t.Fatalf("hôtes visibles : %+v", view.Hosts)
	}
	if host.Version != "" {
		t.Fatalf("version d'hôte exposée : %s", host.Version)
	}
	views := p.AccountHostViews("neuf")
	if len(views) != 1 || views[0]["id"] != "online" {
		t.Fatalf("vues : %v", views)
	}
}

func TestAccountProjectionOnlyCarriesTheChangeCounters(t *testing.T) {
	p := NewProjection()
	p.Metadata[MetadataLive] = json.RawMessage(`{"autoloop":3}`)
	p.Metadata[MetadataLiveAdmin] = json.RawMessage(`{"secrets":7}`)
	p.Metadata["preferences"] = json.RawMessage(`{"theme":"secret-theme"}`)
	data, err := json.Marshal(p.ForAccount("alice"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"live":{"autoloop":3}`) {
		t.Fatalf("an account does not hear about the loops: %s", text)
	}
	if strings.Contains(text, "secrets") || strings.Contains(text, "secret-theme") {
		t.Fatalf("an account reads global metadata: %s", text)
	}
	// A server that announces nothing sends no metadata at all, as before.
	bare, err := json.Marshal(NewProjection().ForAccount("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bare), "metadata") {
		t.Fatalf("metadata sent without counters: %s", bare)
	}
}

func TestOnlyAdminLive(t *testing.T) {
	admin := Operation{Kind: OperationSetMetadata, Key: MetadataLiveAdmin, Metadata: json.RawMessage(`{"sudo":1}`)}
	everyone := Operation{Kind: OperationSetMetadata, Key: MetadataLive, Metadata: json.RawMessage(`{"autoloop":1}`)}
	cases := []struct {
		name  string
		delta *DeltaEnvelope
		want  bool
	}{
		{"nil", nil, false},
		{"empty", &DeltaEnvelope{}, false},
		{"admin pages only", &DeltaEnvelope{Operations: []Operation{admin, admin}}, true},
		{"a topic of every account", &DeltaEnvelope{Operations: []Operation{everyone}}, false},
		{"mixed", &DeltaEnvelope{Operations: []Operation{admin, everyone}}, false},
		{"a session", &DeltaEnvelope{Operations: []Operation{{Kind: OperationRemoveSession, Key: "host/work"}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.delta.OnlyAdminLive(); got != c.want {
				t.Fatalf("OnlyAdminLive = %v, want %v", got, c.want)
			}
		})
	}
}
