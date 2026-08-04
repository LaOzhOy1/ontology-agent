package handler

import "testing"

func TestParseAgentPathDistinguishesPublishedAndDraftRuns(t *testing.T) {
	handler := &Handler{}
	tests := []struct {
		name     string
		path     string
		agentID  string
		nodeID   string
		draftRun bool
		nodeRun  bool
		valid    bool
	}{
		{name: "published workflow", path: "/agents/demo/run", agentID: "demo", valid: true},
		{name: "published node", path: "/agents/demo/nodes/agent/run", agentID: "demo", nodeID: "agent", nodeRun: true, valid: true},
		{name: "draft workflow", path: "/agents/demo/draft/run", agentID: "demo", draftRun: true, valid: true},
		{name: "draft node", path: "/agents/demo/draft/nodes/agent/run", agentID: "demo", nodeID: "agent", draftRun: true, nodeRun: true, valid: true},
		{name: "draft read route", path: "/agents/demo/draft", valid: false},
		{name: "missing node", path: "/agents/demo/draft/nodes//run", valid: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			agentID, nodeID, draftRun, nodeRun, valid := handler.parseAgentPath(test.path)
			if agentID != test.agentID || nodeID != test.nodeID || draftRun != test.draftRun || nodeRun != test.nodeRun || valid != test.valid {
				t.Fatalf(
					"parseAgentPath(%q) = (%q, %q, %t, %t, %t), want (%q, %q, %t, %t, %t)",
					test.path, agentID, nodeID, draftRun, nodeRun, valid,
					test.agentID, test.nodeID, test.draftRun, test.nodeRun, test.valid,
				)
			}
		})
	}
}
