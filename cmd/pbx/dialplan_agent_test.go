package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExpandAgentText(t *testing.T) {
	a := &app{companyName: "Acme", trunks: &trunkRegistry{}}
	exec := &dpExec{from: "+15551230000", did: "3005113"}

	got := a.expandAgentText("  Caller {from} dialled {did} for {company}{trunk}.  ", exec)
	want := "Caller +15551230000 dialled 3005113 for Acme."
	if got != want {
		t.Fatalf("expandAgentText = %q, want %q", got, want)
	}
	if a.expandAgentText("", exec) != "" {
		t.Fatal("empty text must stay empty")
	}
}

func TestDialplanPageHasAgentNode(t *testing.T) {
	rec := httptest.NewRecorder()
	renderPage(rec, "dialplan", "Dial plan")
	body := rec.Body.String()
	for _, want := range []string{
		`data-dp-add="agent"`,
		`data-ref="dpn-aprovider"`,
		`data-ref="dpn-aagent"`,
		`data-ref="dpn-aprompt"`,
		`data-ref="dpn-acontext"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dial plan page lacks %s", want)
		}
	}
}

// An agent that ends after the caller has hung up must not walk or hang up
// anything: the walk is no longer registered.
func TestAgentEndedAfterCallerGoneIsNoop(t *testing.T) {
	a := &app{}
	exec := &dpExec{legID: "leg-1", agentNode: "n1", agentProvider: agentElevenLabs, agentContext: "x"}
	a.dpAgentEnded(exec, "n1", 0)

	if _, _, running := a.agentExec("leg-1"); running {
		t.Fatal("agent still marked running")
	}
	if exec.agentNode != "" || exec.agentContext != "" {
		t.Fatalf("agent state not cleared: %+v", exec)
	}
}
