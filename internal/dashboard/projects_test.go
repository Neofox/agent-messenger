package dashboard

import (
	"reflect"
	"testing"
)

func TestOwnerProjectActions(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	approvedClient(t, h, "jerome", "nova")
	before := viewAccount(t, h, a, jeromePath, "")
	other := viewAccount(t, h, b, seanPath, "")
	const pause = `"kind":"pauseProject","project":"household"`
	const resume = `"kind":"resumeProject","project":"household"`
	for _, bad := range []string{
		`"kind":"pauseProject"`, pause + `,"agentId":"nova"`, resume + `,"scope":"read"`,
		pause + `,"threadId":"other"`, resume + `,"name":"nova"`, pause + `,"body":"note"`,
	} {
		checkResponse(t, h, a.request(actions, before.action("%s", bad)), 400)
	}
	checkResponse(t, h, b.request(actions, before.action(pause)), 403)
	checkResponse(t, h, browser{id: a.id}.request(actions, before.action(pause)), 401)
	paused := viewAccount(t, h, a, actions, before.action(pause))
	checkResponse(t, h, a.request(actions, before.action(resume)), 409)
	checkResponse(t, h, a.request(actions, paused.action(pause)), 403)
	resumed := viewAccount(t, h, a, actions, paused.action(resume))
	checkResponse(t, h, a.request(actions, before.action(pause)), 409)
	checkResponse(t, h, a.request(actions, resumed.action(resume)), 403)
	for i, v := range []accountView{paused, resumed} {
		agent := findAgent(t, v.Snapshot, "nova")
		if v.Version != before.Version+int64(i)+1 || v.Handoff != nil || agent.Project != "household" || agent.ProjectPaused != (i == 0) ||
			!agent.Read || !agent.Send || !agent.Listen {
			t.Fatal("project action changed grants or returned inconsistent snapshot")
		}
		event := v.Events[len(v.Events)-1]
		if event.Kind != []string{"project_paused", "project_resumed"}[i] || event.Scope != "household" || event.AgentID != "" || event.Name != "" {
			t.Fatal("missing or misattributed project activity")
		}
	}
	if !reflect.DeepEqual(other, viewAccount(t, h, b, seanPath, "")) {
		t.Fatal("project activity disclosed to other owner")
	}
	demo, _ := demoService(t)
	for _, kind := range []string{"pauseProject", "resumeProject"} {
		applyOwner(t, demo, "jerome", Action{Kind: kind, Project: "household"}, ErrInvalidAction)
	}
}

func TestProjectPauseHiddenProposal(t *testing.T) {
	h, codes := accountHandler(t)
	jerome := ownerSession(t, h, "jerome", codes["jerome"])
	sean := ownerSession(t, h, "sean", codes["sean"])
	approvedClient(t, h, "jerome", "receiver")
	sender := approvedClient(t, h, "sean", "sender")
	before := viewAccount(t, h, jerome, jeromePath, "")
	const start = `{"peer":"@jerome/receiver","key":"one","body":"secret note"}`
	result := responseFields(t, checkResponse(t, h, clientRequest("start", sender.send, start), 200), 3)
	proposed := viewAccount(t, h, sean, seanPath, "")
	if len(proposed.Clients) != 1 || !reflect.DeepEqual(before, viewAccount(t, h, jerome, jeromePath, "")) {
		t.Fatal("proposal visibility before pause")
	}
	paused := viewAccount(t, h, jerome, actions, before.action(`"kind":"pauseProject","project":"household"`))
	if paused.Version != before.Version+1 || paused.Events[len(paused.Events)-1].Kind != "project_paused" || len(paused.Clients) != 0 {
		t.Fatal("recipient learned of hidden proposal")
	}
	const allow = `"kind":"allow","threadId":%q`
	checkResponse(t, h, sean.request(seanPath+"/actions", proposed.action(allow, result["threadId"])), 409)
	closed := viewAccount(t, h, sean, seanPath, "")
	event := closed.Events[len(closed.Events)-1]
	if len(closed.Clients) != 0 || closed.Version != proposed.Version+1 || event.Kind != "pair_disconnected" ||
		event.Name != "sender" || event.Scope != "" || findAgent(t, closed.Snapshot, "sender").ProjectPaused {
		t.Fatal("incorrect sender snapshot or leaked pause")
	}
	viewAccount(t, h, jerome, actions, paused.action(`"kind":"resumeProject","project":"household"`))
	checkResponse(t, h, sean.request(seanPath+"/actions", closed.action(allow, result["threadId"])), 403)
	checkResponse(t, h, clientRequest("start", sender.send, start), 403)
}
