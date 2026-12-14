package dashboard

import (
	"strings"
	"testing"
)

func TestAutomationOwnerBoundary(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	b := ownerSession(t, h, "sean", codes["sean"])
	approvedProjectClient(t, h, "jerome", "writer", "kite")
	before := viewAccount(t, h, a, jeromePath, "")
	const limits = `"kind":"setAutomationLimits","limits":{"messages":100,"turns":6,"burst":3,"executions":5}`
	const stop = `"kind":"stopAutomation","scope":"project","target":"kite"`
	for _, bad := range []string{
		limits + `,"target":"extra"`, limits + `,"kind":"stopAutomation"`, strings.Replace(limits, `"burst":3,`, "", 1),
		strings.Replace(limits, `"burst":3`, `"burst":0`, 1), strings.Replace(limits, `"turns":6`, `"turns":null`, 1),
		strings.Replace(limits, `"messages":100`, `"messages":10001`, 1), strings.Replace(limits, `"executions":5`, `"executions":-1`, 1),
		`"kind":"setAutomationLimits","limits":{}`, stop + `,"limits":null`, stop + `,"agentId":"extra"`,
		`"kind":"stopAutomation","scope":"project"`, `"kind":"resumeAutomation","scope":"owner","target":"jerome"`,
	} {
		checkResponse(t, h, a.request(actions, before.action("%s", bad)), 400)
	}
	for _, update := range []string{limits, stop} {
		body := before.action("%s", update)
		checkResponse(t, h, browser{}.request(actions, body), 401)
		checkResponse(t, h, b.request(actions, body), 403)
		demo := startDemo(t)
		exchange(t, request(t, demo, "POST", actions, body), 400)
	}
	other := viewAccount(t, h, b, seanPath, "")
	checkResponse(t, h, b.request(seanPath+"/actions", other.action(stop)), 403)
	saved := viewAccount(t, h, a, actions, before.action(limits))
	checkResponse(t, h, a.request(actions, before.action(stop)), 409)
	stopped := viewAccount(t, h, a, actions, saved.action(stop))
	if stopped.Automation == nil || stopped.Automation.Limits.Messages != 100 || stopped.Version != before.Version+2 || len(stopped.Automation.Targets) != 2 {
		t.Fatal("unexpected stop result", stopped.Automation)
	}
	project := stopped.Automation.Targets[1]
	if !project.Stopped || project.Scope != "project" || project.Target != "kite" {
		t.Fatal("missing stop", project)
	}
	resumed := viewAccount(t, h, a, actions, stopped.action("%s", strings.Replace(stop, "stopAutomation", "resumeAutomation", 1)))
	if resumed.Automation.Targets[1].Stopped {
		t.Fatal("stop retained")
	}
}
