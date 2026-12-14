package main

import (
	"context"
	"strings"
	"time"

	voiceblender "github.com/VoiceBlender/voiceblender-go"
)

// agentDrainDelay lets the agent's last words, still buffered on the leg when
// its session ends, play out before the dial plan moves on or hangs up.
const agentDrainDelay = 2 * time.Second

// defaultAgentPrompt is the Deepgram agent's system prompt when the node sets none.
const defaultAgentPrompt = "You are a helpful virtual assistant answering phone calls for {company}. " +
	"Be warm, concise and professional. Keep responses to one or two sentences."

// dpAgent hands the (answered) caller to an AI voice agent. The node's context
// text — with {from}, {did}, {trunk} and {company} filled in for this call — is
// given to the agent: an ElevenLabs agent receives it as a contextual_update
// once connected (and as the {{context}} dynamic variable); a Deepgram agent
// gets it appended to its system prompt. When the agent session ends the walk
// continues at the node's "done" output, or the caller is hung up.
func (a *app) dpAgent(exec *dpExec, node *DPNode) {
	if !exec.isAnswered() {
		a.dpAnswer(exec, node.ID) // the agent needs an established media path
		return
	}
	provider := node.param("provider", agentElevenLabs)
	ctxText := a.expandAgentText(node.param("context", ""), exec)

	exec.mu.Lock()
	exec.agentNode = node.ID
	exec.agentProvider = provider
	exec.agentContext = ctxText
	exec.mu.Unlock()
	a.notifyChanged()

	var err error
	switch provider {
	case agentDeepgram:
		err = a.startDeepgramAgent(exec, node, ctxText)
	default:
		err = a.startElevenLabsAgent(exec, node, ctxText)
	}
	if err != nil {
		a.log.Warn("dial plan agent failed", "leg_id", exec.legID, "provider", provider, "error", err)
		a.dpTrace(exec.legID, node.ID, "agent failed: "+err.Error())
		a.dpAgentEnded(exec, node.ID, 0)
		return
	}
	a.log.Info("dial plan agent", "leg_id", exec.legID, "provider", provider, "context", ctxText != "")
}

func (a *app) startElevenLabsAgent(exec *dpExec, node *DPNode, ctxText string) error {
	vars := map[string]string{}
	for k, v := range map[string]string{
		"leg_id":       exec.legID,
		"caller":       exec.from,
		"did":          exec.did,
		"trunk":        a.trunkName(exec.trunkID),
		"company_name": a.companyName,
		"context":      ctxText,
	} {
		if v != "" {
			vars[k] = v
		}
	}
	_, err := a.vsi().LegAgentElevenlabs(context.Background(), voiceblender.AgentElevenLabsPayload{
		ID:               exec.legID,
		AgentID:          node.param("agent_id", ""),
		FirstMessage:     a.expandAgentText(node.param("greeting", ""), exec),
		Language:         node.param("language", ""),
		DynamicVariables: vars,
		APIKey:           a.elevenLabsAPIKey,
	})
	return err
}

func (a *app) startDeepgramAgent(exec *dpExec, node *DPNode, ctxText string) error {
	prompt := a.expandAgentText(node.param("prompt", defaultAgentPrompt), exec)
	if ctxText != "" {
		prompt += "\n\nContext for this call:\n" + ctxText
	}
	settings := map[string]any{
		"agent": map[string]any{
			"listen": map[string]any{"provider": map[string]any{"type": "deepgram", "model": "nova-3"}},
			"think": map[string]any{
				"provider": map[string]any{"type": "open_ai", "model": "gpt-4o-mini"},
				"prompt":   prompt,
			},
			"speak": map[string]any{"provider": map[string]any{"type": "deepgram", "model": "aura-2-asteria-en"}},
		},
	}
	_, err := a.vsi().LegAgentDeepgram(context.Background(), voiceblender.AgentDeepgramPayload{
		ID:       exec.legID,
		Settings: settings,
		Greeting: a.expandAgentText(node.param("greeting", ""), exec),
		Language: node.param("language", ""),
		APIKey:   a.deepgramAPIKey,
	})
	return err
}

// expandAgentText fills the per-call placeholders in an agent node's text.
func (a *app) expandAgentText(s string, exec *dpExec) string {
	if s == "" {
		return ""
	}
	return strings.TrimSpace(strings.NewReplacer(
		"{from}", exec.from,
		"{did}", exec.did,
		"{trunk}", a.trunkName(exec.trunkID),
		"{company}", a.companyName,
	).Replace(s))
}

// agentExec returns the dial-plan walk whose agent node currently owns legID.
func (a *app) agentExec(legID string) (*dpExec, string, bool) {
	v, ok := a.dpExecs.Load(legID)
	if !ok {
		return nil, "", false
	}
	exec := v.(*dpExec)
	exec.mu.Lock()
	nodeID := exec.agentNode
	exec.mu.Unlock()
	return exec, nodeID, nodeID != ""
}

// dpOnAgentConnected traces the agent's conversation and, for ElevenLabs,
// delivers the node's context as a contextual_update.
func (a *app) dpOnAgentConnected(legID, conversationID string) {
	exec, nodeID, ok := a.agentExec(legID)
	if !ok {
		return
	}
	a.dpTrace(legID, nodeID, "agent connected · conversation "+conversationID)

	exec.mu.Lock()
	provider, ctxText := exec.agentProvider, exec.agentContext
	exec.mu.Unlock()
	if provider != agentElevenLabs || ctxText == "" {
		return
	}
	if _, err := a.vsi().LegAgentMessage(context.Background(), voiceblender.AgentMessagePayload{ID: legID, Message: ctxText}); err != nil {
		a.log.Warn("agent context", "leg_id", legID, "error", err)
		a.dpTrace(legID, nodeID, "context not delivered: "+err.Error())
		return
	}
	a.dpTrace(legID, nodeID, "context sent to agent")
}

// dpOnAgentDisconnected continues the walk once the agent session ends.
func (a *app) dpOnAgentDisconnected(legID string) {
	exec, nodeID, ok := a.agentExec(legID)
	if !ok {
		return
	}
	a.dpTrace(legID, nodeID, "agent ended")
	a.dpAgentEnded(exec, nodeID, agentDrainDelay)
}

// dpAgentEnded follows the agent node's "done" output after delay, or hangs
// up when it isn't wired. Nothing happens if the caller has gone meanwhile.
func (a *app) dpAgentEnded(exec *dpExec, nodeID string, delay time.Duration) {
	exec.mu.Lock()
	exec.agentNode, exec.agentProvider, exec.agentContext = "", "", ""
	exec.mu.Unlock()
	a.notifyChanged()

	time.AfterFunc(delay, func() {
		if v, ok := a.dpExecs.Load(exec.legID); !ok || v.(*dpExec) != exec {
			return
		}
		g := a.dialplan.get(exec.tenantID)
		next := g.edgeTo(nodeID, dpPortDone)
		if next == "" {
			a.dpExecs.Delete(exec.legID)
			a.hangup(exec.legID, "")
			return
		}
		a.dpWalk(exec, g, next, 0)
	})
}
