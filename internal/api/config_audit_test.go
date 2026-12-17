package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

func TestChangedFieldNamesComparesByContent(t *testing.T) {
	one, other := 1.0, 1.0
	got := changedFieldNames([]auditField{
		{"same pointer value", &one, &other},
		{"config spacing", json.RawMessage(`{"host": "a"}`), json.RawMessage(`{"host":"a"}`)},
		{"config value", json.RawMessage(`{"host":"a"}`), json.RawMessage(`{"host":"b"}`)},
		{"nil and empty pointer", (*float64)(nil), &one},
		{"slice order", []int{1, 2}, []int{2, 1}},
		{"same slice", []string{"a"}, []string{"a"}},
	})
	want := []string{"config value", "nil and empty pointer", "slice order"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	if got := withoutField([]string{"enabled", "name"}, "enabled"); !reflect.DeepEqual(got, []string{"name"}) {
		t.Fatalf("withoutField = %v", got)
	}
}

// Every configuration change leaves an entry naming who did it and what it
// touched; an edit lists the fields that changed and never their content.
func TestConfigurationChangesAreAuditedIntegration(t *testing.T) {
	f := newUsersFixture(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	const secret = "secret-body-must-not-reach-the-audit-log"

	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		rec := f.do(method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, body=%s", method, path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	entry := func(action, target string) map[string]any {
		t.Helper()
		e := f.auditFor(action, target)
		if e == nil {
			t.Fatalf("no %s entry for %s", action, target)
		}
		if e.Actor != f.admin.ID {
			t.Errorf("%s actor = %q, want %q", action, e.Actor, f.admin.ID)
		}
		if strings.Contains(string(e.Detail), secret) {
			t.Errorf("%s detail carries a body or note: %s", action, e.Detail)
		}
		return f.auditDetail(e, action)
	}
	count := func(action, target string) int {
		t.Helper()
		entries, _, err := f.store.ListAudit(ctx, store.AuditFilter{Action: action, Target: target, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range entries {
			if e.Action == action {
				n++
			}
		}
		return n
	}
	changed := func(d map[string]any) []string {
		raw, _ := d["changed"].([]any)
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			out = append(out, v.(string))
		}
		return out
	}

	// Clients, sites and departments.
	client := call(http.MethodPost, "/api/clients", `{"name":"Acme `+suffix+`"}`, http.StatusCreated)
	clientID := client["id"].(string)
	if d := entry("client.create", clientID); d["name"] != "Acme "+suffix {
		t.Errorf("client.create detail = %v", d)
	}
	call(http.MethodPatch, "/api/clients/"+clientID, `{"name":"Acme Ltd `+suffix+`"}`, http.StatusOK)
	if d := entry("client.update", clientID); d["name"] != "Acme Ltd "+suffix || d["previous_name"] != "Acme "+suffix {
		t.Errorf("client.update detail = %v", d)
	}
	site := call(http.MethodPost, "/api/sites", `{"client_id":"`+clientID+`","name":"HQ `+suffix+`"}`, http.StatusCreated)
	siteID := site["id"].(string)
	if d := entry("site.create", siteID); d["name"] != "HQ "+suffix || d["client_id"] != clientID {
		t.Errorf("site.create detail = %v", d)
	}
	call(http.MethodPatch, "/api/sites/"+siteID, `{"name":"Head office `+suffix+`"}`, http.StatusOK)
	if d := entry("site.update", siteID); d["previous_name"] != "HQ "+suffix {
		t.Errorf("site.update detail = %v", d)
	}
	group := call(http.MethodPost, "/api/groups", `{"name":"Finance `+suffix+`","site_id":"`+siteID+`"}`, http.StatusCreated)
	if d := entry("group.create", group["id"].(string)); d["name"] != "Finance "+suffix || d["site_id"] != siteID {
		t.Errorf("group.create detail = %v", d)
	}

	// A device's description and note: which changed, never the text.
	agent, err := f.store.CreateAgent(ctx, "AUDIT-"+suffix, "linux", "amd64", "0.14.0", "tok-"+suffix, &siteID, nil)
	if err != nil {
		t.Fatal(err)
	}
	call(http.MethodPatch, "/api/devices/"+agent.ID, `{"description":"","note":"`+secret+`"}`, http.StatusOK)
	if d := entry("device.update", agent.ID); d["hostname"] != agent.Hostname || !reflect.DeepEqual(changed(d), []string{"note"}) {
		t.Errorf("device.update detail = %v", d)
	}
	call(http.MethodPatch, "/api/devices/"+agent.ID, `{"description":"","note":"`+secret+`"}`, http.StatusOK)
	if n := count("device.update", agent.ID); n != 1 {
		t.Errorf("saving the same description and note again wrote %d device.update entries, want 1", n)
	}

	// A policy, and a check and a task on it.
	policy := call(http.MethodPost, "/api/policies", `{"name":"Baseline `+suffix+`"}`, http.StatusCreated)
	policyID := policy["id"].(string)
	if d := entry("policy.create", policyID); d["name"] != "Baseline "+suffix {
		t.Errorf("policy.create detail = %v", d)
	}
	checkBody := func(interval int, spacing string) string {
		return `{"type":"ping","name":"Gateway ` + suffix + `","policy_id":"` + policyID + `","config":{"host":` + spacing + `"10.0.0.1"},"interval_sec":` + strconv.Itoa(interval) + `,"enabled":true}`
	}
	check := call(http.MethodPost, "/api/checks", checkBody(60, ""), http.StatusCreated)
	checkID := check["id"].(string)
	if d := entry("check.create", checkID); d["name"] != "Gateway "+suffix || d["type"] != "ping" || d["policy_id"] != policyID || d["targets"] != float64(1) {
		t.Errorf("check.create detail = %v", d)
	}
	call(http.MethodPut, "/api/checks/"+checkID, checkBody(120, " "), http.StatusOK)
	if d := entry("check.update", checkID); !reflect.DeepEqual(changed(d), []string{"interval_sec"}) {
		t.Errorf("check.update changed = %v, want only interval_sec (the settings were only respaced)", changed(d))
	}
	call(http.MethodPut, "/api/checks/"+checkID, checkBody(120, ""), http.StatusOK)
	if n := count("check.update", checkID); n != 1 {
		t.Errorf("an edit that changed nothing wrote a check.update entry (%d)", n)
	}
	call(http.MethodDelete, "/api/checks/"+checkID, "", http.StatusOK)
	if d := entry("check.delete", checkID); d["name"] != "Gateway "+suffix {
		t.Errorf("check.delete detail = %v", d)
	}

	taskBody := func(script string) string {
		return `{"name":"Cleanup ` + suffix + `","shell":"bash","script":"echo ` + script + `","schedule_kind":"interval","interval_sec":3600,"enabled":true,"policy_id":"` + policyID + `"}`
	}
	task := call(http.MethodPost, "/api/tasks", taskBody("one"), http.StatusCreated)
	taskID := task["id"].(string)
	if d := entry("task.create", taskID); d["name"] != "Cleanup "+suffix || d["schedule_kind"] != "interval" || d["policy_id"] != policyID {
		t.Errorf("task.create detail = %v", d)
	}
	call(http.MethodPut, "/api/tasks/"+taskID, taskBody(secret), http.StatusOK)
	if d := entry("task.update", taskID); !reflect.DeepEqual(changed(d), []string{"script"}) {
		t.Errorf("task.update changed = %v, want [script]", changed(d))
	}
	call(http.MethodDelete, "/api/tasks/"+taskID, "", http.StatusOK)
	if d := entry("task.delete", taskID); d["name"] != "Cleanup "+suffix {
		t.Errorf("task.delete detail = %v", d)
	}
	call(http.MethodDelete, "/api/policies/"+policyID, "", http.StatusOK)
	if d := entry("policy.delete", policyID); d["name"] != "Baseline "+suffix {
		t.Errorf("policy.delete detail = %v", d)
	}

	// A library script.
	script := call(http.MethodPost, "/api/scripts", `{"name":"Disk report `+suffix+`","shell":"bash","body":"df -h"}`, http.StatusCreated)
	scriptID := script["id"].(string)
	if d := entry("script.create", scriptID); d["name"] != "Disk report "+suffix || d["shell"] != "bash" {
		t.Errorf("script.create detail = %v", d)
	}
	call(http.MethodPut, "/api/scripts/"+scriptID, `{"name":"Disk report `+suffix+`","shell":"bash","body":"`+secret+`"}`, http.StatusOK)
	if d := entry("script.update", scriptID); !reflect.DeepEqual(changed(d), []string{"body"}) {
		t.Errorf("script.update changed = %v, want [body]", changed(d))
	}
	call(http.MethodDelete, "/api/scripts/"+scriptID, "", http.StatusOK)
	if d := entry("script.delete", scriptID); d["name"] != "Disk report "+suffix {
		t.Errorf("script.delete detail = %v", d)
	}
	// Deleting what does not exist changes nothing and records nothing.
	missing := uuid.NewString()
	call(http.MethodDelete, "/api/scripts/"+missing, "", http.StatusNotFound)
	call(http.MethodDelete, "/api/clients/"+missing, "", http.StatusNotFound)
	if n := count("script.delete", missing) + count("client.delete", missing); n != 0 {
		t.Errorf("deleting unknown objects wrote %d audit entries", n)
	}

	// Removing the site and the client keeps their names in the trail.
	if err := f.store.DeleteAgent(ctx, agent.ID); err != nil {
		t.Fatal(err)
	}
	call(http.MethodDelete, "/api/sites/"+siteID, "", http.StatusOK)
	if d := entry("site.delete", siteID); d["name"] != "Head office "+suffix {
		t.Errorf("site.delete detail = %v", d)
	}
	call(http.MethodDelete, "/api/clients/"+clientID, "", http.StatusOK)
	if d := entry("client.delete", clientID); d["name"] != "Acme Ltd "+suffix {
		t.Errorf("client.delete detail = %v", d)
	}
}

// jsonFieldNames lists a struct's JSON field names.
func jsonFieldNames(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}

func auditFieldNames(fields []auditField) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.name
	}
	return out
}

// A field added to a check, a task or a library script must be compared by its
// update's audit entry or listed here as one an edit cannot change; otherwise
// an edit of only that field would leave no entry at all.
func TestConfigAuditFieldsCoverEveryEditableField(t *testing.T) {
	notEditable := map[string]bool{
		"id": true, "created_at": true, "updated_at": true, "proposed_by": true, "approved_by": true,
		// Where an object applies is audited by its own entries (attach,
		// detach, targets on a task edit).
		"attachments": true, "agent_id": true, "policy_id": true,
		// Read-only views computed for the console.
		"instances": true, "summary": true, "content_hash": true, "pending": true,
		// A library script's AI release has its own audited action.
		"ai_released_by": true, "ai_released_at": true, "ai_released_hash": true, "ai_released": true,
		// A library script's offline Ed25519 signature has its own audited actions.
		"signature": true, "signed_hash": true, "signed_by": true, "signed_at": true, "signed": true,
	}
	for _, tc := range []struct {
		name   string
		typ    reflect.Type
		fields []auditField
	}{
		{"check", reflect.TypeOf(models.Check{}), checkAuditFields(&models.Check{}, &models.Check{})},
		{"task", reflect.TypeOf(models.Task{}), taskAuditFields(&models.Task{}, &models.Task{})},
		{"script", reflect.TypeOf(models.Script{}), scriptAuditFields(&models.Script{}, &models.Script{})},
	} {
		var editable []string
		for _, n := range jsonFieldNames(tc.typ) {
			if !notEditable[n] {
				editable = append(editable, n)
			}
		}
		got := auditFieldNames(tc.fields)
		sort.Strings(editable)
		sort.Strings(got)
		if !reflect.DeepEqual(got, editable) {
			t.Errorf("%s: audited fields %v, editable fields %v", tc.name, got, editable)
		}
	}
}

// changeField gives the field a value different from the one it has.
func changeField(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "x")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1.5)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		if p.Elem().Kind() != reflect.Struct {
			changeField(t, p.Elem())
		}
		v.Set(p)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 { // json.RawMessage
			v.SetBytes([]byte(`{"changed":true}`))
			return
		}
		v.Set(reflect.Append(v, reflect.Zero(v.Type().Elem())))
	default:
		t.Fatalf("no way to change a %s field", v.Kind())
	}
}

func fieldByJSONName(t *testing.T, v reflect.Value, name string) reflect.Value {
	t.Helper()
	for i := 0; i < v.NumField(); i++ {
		if n, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ","); n == name {
			return v.Field(i)
		}
	}
	t.Fatalf("%s has no field %q", v.Type(), name)
	return reflect.Value{}
}

// Changing any one audited field names that field, and only that one.
func TestConfigAuditFieldsReportExactlyTheFieldThatChanged(t *testing.T) {
	type kind struct {
		name   string
		object any
		fields func(before, after any) []auditField
	}
	for _, k := range []kind{
		{"check", models.Check{}, func(b, a any) []auditField { return checkAuditFields(b.(*models.Check), a.(*models.Check)) }},
		{"task", models.Task{}, func(b, a any) []auditField { return taskAuditFields(b.(*models.Task), a.(*models.Task)) }},
		{"script", models.Script{}, func(b, a any) []auditField { return scriptAuditFields(b.(*models.Script), a.(*models.Script)) }},
	} {
		before := reflect.New(reflect.TypeOf(k.object))
		if same := changedFieldNames(k.fields(before.Interface(), before.Interface())); len(same) != 0 {
			t.Errorf("%s: an unchanged object reports %v", k.name, same)
		}
		for _, name := range auditFieldNames(k.fields(before.Interface(), before.Interface())) {
			after := reflect.New(reflect.TypeOf(k.object))
			after.Elem().Set(before.Elem())
			changeField(t, fieldByJSONName(t, after.Elem(), name))
			if got := changedFieldNames(k.fields(before.Interface(), after.Interface())); !reflect.DeepEqual(got, []string{name}) {
				t.Errorf("%s: changing %s reports %v", k.name, name, got)
			}
		}
	}
}

// The summaries an entry carries name the object; a check's settings, a task's
// inline script and a library script's body and arguments stay on the object.
func TestConfigAuditDetailsNeverCarryContent(t *testing.T) {
	const secret = "password=hunter2"
	encode := func(d map[string]any) string {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	agent, other, policy := uuid.NewString(), uuid.NewString(), uuid.NewString()

	c := &models.Check{Name: "Gateway", Type: models.CheckPing, Config: json.RawMessage(`{"host":"` + secret + `"}`), IntervalSec: 60, Enabled: true, Attachments: models.OnAgent(&agent)}
	d := checkAuditDetail(c)
	if s := encode(d); strings.Contains(s, secret) {
		t.Errorf("check detail carries its settings: %s", s)
	}
	if d["targets"] != 1 || d["agent_id"] != agent || d["name"] != "Gateway" || d["interval_sec"] != 60 {
		t.Errorf("check detail = %v", d)
	}
	c.Attachments = append(models.OnAgent(&agent), models.OnAgent(&other)...)
	if d := checkAuditDetail(c); d["targets"] != 2 || d["agent_id"] != nil {
		t.Errorf("a check on two devices names one of them: %v", d)
	}

	scriptID := uuid.NewString()
	task := &models.Task{Name: "Restart Spooler", Shell: "powershell", Script: "net use " + secret, ScheduleKind: models.ScheduleCheckFailure,
		TriggerCheckIDs: []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}, Attachments: []models.Attachment{{PolicyID: &policy}}}
	d = taskAuditDetail(task)
	if s := encode(d); strings.Contains(s, secret) {
		t.Errorf("task detail carries its script: %s", s)
	}
	if d["trigger_checks"] != 3 || d["targets"] != nil || d["script_id"] != nil {
		t.Errorf("check-failure task detail = %v", d)
	}
	task.ScheduleKind, task.ScriptID = models.ScheduleInterval, &scriptID
	if d := taskAuditDetail(task); d["targets"] != 1 || d["policy_id"] != policy || d["script_id"] != scriptID || d["trigger_checks"] != nil {
		t.Errorf("interval task detail = %v", d)
	}

	sc := &models.Script{Name: "Map drive", Shell: "powershell", Category: "Network", Body: "net use " + secret, DefaultArgs: secret, Variables: []string{"SMTP_HOST", "SMTP_PASS"}}
	d = scriptAuditDetail(sc)
	if s := encode(d); strings.Contains(s, secret) {
		t.Errorf("script detail carries its body or arguments: %s", s)
	}
	if d["variables"] != 2 || d["name"] != "Map drive" {
		t.Errorf("script detail = %v", d)
	}
}
