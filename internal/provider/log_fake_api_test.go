package provider_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	fakeFreeCell    = "The logs of a free application or service are always stored and never sent to a log receiver."
	fakeFreeStorage = "Log storage cannot be turned off for an application or service on free compute or on the free plan."
	fakeUnknownRow  = "This workspace has no such project, application or service with logs of its own."
	fakeNothingPaid = "A log receiver can be turned on once there is a paid application, service or resource here."
	fakeOtherRegion = "This log receiver cannot be turned on for an application or service in this region."

	logTargetID        = "0b8f4c1e-6f0a-4c57-9b1c-2f7f5d1a9e01"
	logPrivateTargetID = "0b8f4c1e-6f0a-4c57-9b1c-2f7f5d1a9e02"
)

var (
	fakeIndexName    = regexp.MustCompile(`^[^-_+\sA-Z\\/*?"<>|,#:{}][^\sA-Z\\/*?"<>|,#:{}]*$`)
	fakePlaceholders = regexp.MustCompile(`\{(?:app|project|date)\}`)
	fakeCredentials  = map[string][]string{
		"none":    {},
		"basic":   {"username", "password"},
		"api_key": {"api_key"},
		"aws":     {"access_key_id", "secret_access_key", "region", "service"},
	}
	fakeDestination = []string{"endpoint", "target_app_uuid", "target_port", "target_scheme", "ca_certificate", "tls_server_name"}
)

type fakeCell struct {
	value     string
	automatic bool
}

type fakeLogRow struct {
	level, uuid, name string
	project           string
	region            string
	free              bool
	attached          bool
	storage           string
	cells             map[string]fakeCell
}

type fakeLogReceiver struct {
	fields      map[string]any
	credentials map[string]any
}

type fakeLogAPI struct {
	mu        sync.Mutex
	rows      []*fakeLogRow
	receivers map[string]*fakeLogReceiver
	created   int
	requests  []string
	bodies    []map[string]any
	wentOff   []string
	namesOnly bool
	refuse    int
	refuseSay string
	failNth   map[string]int
	server    *httptest.Server
}

func newFakeLogAPI(t *testing.T) *fakeLogAPI {
	f := &fakeLogAPI{receivers: map[string]*fakeLogReceiver{}, failNth: map[string]int{}, rows: []*fakeLogRow{
		{level: "workspace", uuid: "ws1", storage: "on"},
		{level: "project", uuid: "p1"},
		{level: "app", uuid: "a1", project: "p1", region: "eu"},
		{level: "app", uuid: "a2", project: "p1", region: "eu"},
		{level: "app", uuid: "free1", project: "p1", region: "eu", free: true},
		{level: "service", uuid: "s1", project: "p1", region: "eu"},
		{level: "project", uuid: "hobby"},
		{level: "app", uuid: "free2", project: "hobby", region: "eu", free: true},
		{level: "project", uuid: "empty"},
		{level: "app", uuid: "far", project: "p1", region: "us"},
		{level: "app", uuid: "unplaced", project: "p1"},
		{level: "app", uuid: logTargetID, project: "p1", region: "eu"},
		{level: "app", uuid: logPrivateTargetID, project: "p1", region: "eu", attached: true},
	}}
	for _, row := range f.rows {
		row.name, row.cells = "name of "+row.uuid, map[string]fakeCell{}
		if row.storage == "" {
			row.storage = "inherit"
		}
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeLogAPI) do(change func()) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		change()
	}
}

func (f *fakeLogAPI) row(level, uuid string) *fakeLogRow {
	for _, row := range f.rows {
		if row.level == level && row.uuid == uuid {
			return row
		}
	}
	return nil
}

func (f *fakeLogAPI) failOn(request string, nth int) {
	f.failNth[request] = nth
}

func (f *fakeLogAPI) paid(row *fakeLogRow) bool {
	if row.region != "" {
		return !row.free
	}
	if row.level == "app" || row.level == "service" {
		return false
	}
	found, paid, anywhere := false, false, false
	for _, other := range f.rows {
		if other.region == "" {
			continue
		}
		anywhere = anywhere || !other.free
		if other.project == row.uuid {
			found, paid = true, paid || !other.free
		}
	}
	if found {
		return paid
	}
	return anywhere
}

func (f *fakeLogAPI) stopFree(row *fakeLogRow) {
	for uuid := range f.receivers {
		if cell, ok := row.cells[uuid]; !ok || cell.value == "on" {
			row.cells[uuid] = fakeCell{"off", true}
		}
	}
}

func (f *fakeLogAPI) setFree(uuid string, free bool) func() {
	return f.do(func() {
		row := f.row("app", uuid)
		if row.free = free; free {
			f.stopFree(row)
		}
	})
}

func (f *fakeLogAPI) setCell(level, uuid, receiver, value string) func() {
	return f.do(func() { f.row(level, uuid).cells[receiver] = fakeCell{value: value} })
}

func (f *fakeLogAPI) clearLog() {
	f.requests, f.bodies, f.wentOff = nil, nil, nil
}

func (f *fakeLogAPI) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, request := range f.requests {
		if strings.HasPrefix(request, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeLogAPI) answer(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeLogAPI) shown(r *fakeLogReceiver) map[string]any {
	if f.namesOnly {
		return map[string]any{"uuid": r.fields["uuid"], "name": r.fields["name"]}
	}
	out := map[string]any{"created_at": "2026-11-03T10:00:00Z", "updated_at": "2026-11-03T10:00:00Z"}
	for k, v := range r.fields {
		out[k] = v
	}
	set := []string{}
	for _, field := range fakeCredentials[r.credentials["type"].(string)] {
		set = append(set, field)
	}
	out["credentials"] = map[string]any{"type": r.credentials["type"], "set": set}
	return out
}

func (f *fakeLogAPI) badParams(in map[string]any) string {
	for _, field := range []string{"name", "enabled", "default_on"} {
		if v, ok := in[field]; ok && (v == nil || v == "") {
			return field + " is empty"
		}
	}
	if v, ok := in["target_port"].(float64); ok && (v < 1 || v > 65535) {
		return "target_port does not have a valid value"
	}
	if v, ok := in["target_scheme"].(string); ok && v != "http" && v != "https" {
		return "target_scheme does not have a valid value"
	}
	return ""
}

func (f *fakeLogAPI) save(r *fakeLogReceiver, in map[string]any) map[string][]string {
	details := map[string][]string{}
	fail := func(field, message string) { details[field] = append(details[field], message) }
	next := map[string]any{}
	for k, v := range r.fields {
		next[k] = v
	}
	settings := map[string]any{"index": "", "mode": "index", "pipeline": "", "parse_json": false, "json_field": "json"}
	if stored, ok := next["settings"].(map[string]any); ok {
		for k, v := range stored {
			settings[k] = v
		}
	}
	for k, v := range in {
		switch k {
		case "settings":
			for name, value := range v.(map[string]any) {
				settings[name] = value
			}
		case "credentials":
		case "target_app_uuid":
			next[k] = v
			if uuid, ok := v.(string); ok {
				next[k] = strings.ToLower(uuid)
			}
		default:
			next[k] = v
		}
	}
	next["settings"] = settings
	credentials := r.credentials
	sent, isSent := in["credentials"].(map[string]any)
	if isSent {
		fields := fakeCredentials[sent["type"].(string)]
		credentials = map[string]any{"type": sent["type"]}
		for _, field := range fields {
			if sent[field] == nil || sent[field] == "" {
				fail("credentials", "need "+field)
			}
			credentials[field] = sent[field]
		}
	}
	index := fakePlaceholders.ReplaceAllString(settings["index"].(string), "x")
	if !fakeIndexName.MatchString(index) {
		fail("settings", "need an index name OpenSearch allows")
	}
	endpoint, _ := next["endpoint"].(string)
	target, _ := next["target_app_uuid"].(string)
	if (endpoint == "") == (target == "") {
		fail("base", "Set either a public endpoint or an application of this workspace as the target.")
	}
	if endpoint != "" && !strings.HasPrefix(endpoint, "https://") {
		fail("endpoint", "must be an https URL")
	}
	if strings.Contains(endpoint, "internal") {
		fail("endpoint", "must not point to an internal address")
	}
	if target != "" && target != r.fields["target_app_uuid"] {
		switch app := f.row("app", target); {
		case app == nil || app.region == "":
			fail("target_app_uuid", "must be an application of this workspace that runs on a resource")
		case app.attached:
			fail("target_app_uuid", "must not be attached to a private network")
		default:
			for _, row := range f.rows {
				if uuid, _ := r.fields["uuid"].(string); row.region != "" && row.region != app.region && row.cells[uuid].value == "on" {
					fail("target_app_uuid", "is in another region than an application or service this log receiver is turned on for, which needs a public endpoint")
				}
			}
		}
	}
	if target != "" && next["target_port"] == nil {
		fail("target_port", "is not a number")
	}
	for uuid, other := range f.receivers {
		if uuid != next["uuid"] && other.fields["name"] == next["name"] {
			fail("name", "has already been taken")
		}
	}
	if r.credentials != nil && r.credentials["type"] != "none" && !isSent {
		for _, field := range fakeDestination {
			if r.fields[field] != next[field] {
				fail("credentials", "must be sent again when the destination or its TLS checks change: "+strings.Join(fakeCredentials[r.credentials["type"].(string)], ", "))
				break
			}
		}
	}
	if len(details) > 0 {
		return details
	}
	r.fields, r.credentials = next, credentials
	return nil
}

func (f *fakeLogAPI) refusal(row *fakeLogRow, column, value string) string {
	if row == nil {
		return fakeUnknownRow
	}
	if column == "log_storage" {
		switch {
		case row.storage == value:
			return ""
		case row.level == "workspace" && value == "inherit":
			return "A workspace has nothing to inherit from. Choose on or off."
		case row.free && value == "off":
			return fakeFreeStorage
		case row.free && value == "on":
			return fakeFreeCell
		case value == "off" && row.region == "" && !f.paid(row) && row.level != "app":
			return "Log storage can be turned off once there is a paid application, service or resource here."
		}
		return ""
	}
	if f.receivers[column] == nil {
		return "This workspace has no such log receiver."
	}
	current := "inherit"
	if cell, ok := row.cells[column]; ok {
		current = cell.value
	}
	if row.free && value != "off" && value != current {
		return fakeFreeCell
	}
	if value != "on" || current == "on" {
		return ""
	}
	if !f.paid(row) {
		return fakeNothingPaid
	}
	if target, _ := f.receivers[column].fields["target_app_uuid"].(string); target != "" && row.region != "" {
		if app := f.row("app", target); app != nil && app.region != row.region {
			return fakeOtherRegion
		}
	}
	return ""
}

func (f *fakeLogAPI) route(w http.ResponseWriter, in map[string]any) {
	cells, _ := in["cells"].([]any)
	if len(cells) == 0 || len(cells) > 500 {
		f.answer(w, 422, map[string]any{"error": "One request can change at most 500 cells."})
		return
	}
	refused := []any{}
	given := map[string]bool{}
	for _, c := range cells {
		cell := c.(map[string]any)
		if !slices.Contains([]any{"on", "off", "inherit"}, cell["value"]) {
			f.answer(w, 400, map[string]any{"error": "cells[0][value] does not have a valid value"})
			return
		}
		place := fmt.Sprint(cell["level"], cell["uuid"], cell["column"])
		if given[place] {
			f.answer(w, 422, map[string]any{"error": "This setting is given twice."})
			return
		}
		given[place] = true
		row := f.row(cell["level"].(string), cell["uuid"].(string))
		if reason := f.refusal(row, cell["column"].(string), cell["value"].(string)); reason != "" {
			cell["error"] = reason
			refused = append(refused, cell)
		}
	}
	if len(refused) > 0 {
		f.answer(w, 422, map[string]any{"error": refused[0].(map[string]any)["error"], "cells": refused})
		return
	}
	for _, c := range cells {
		cell := c.(map[string]any)
		row, column, value := f.row(cell["level"].(string), cell["uuid"].(string)), cell["column"].(string), cell["value"].(string)
		switch {
		case column == "log_storage":
			row.storage = value
		case value == "inherit":
			delete(row.cells, column)
		case row.free && row.cells[column].value == value:
		default:
			row.cells[column] = fakeCell{value: value}
		}
	}
	f.answer(w, 200, map[string]any{"cells": cells})
}

func (f *fakeLogAPI) result(row *fakeLogRow, receiver string) string {
	if row.free {
		return "off"
	}
	if cell, ok := row.cells[receiver]; ok {
		return cell.value
	}
	if project := f.row("project", row.project); project != nil {
		return f.result(project, receiver)
	}
	return map[bool]string{true: "on", false: "off"}[f.receivers[receiver].fields["default_on"].(bool)]
}

func (f *fakeLogAPI) workloadsOn() []string {
	on := []string{}
	for uuid := range f.receivers {
		for _, row := range f.rows {
			if row.region != "" && f.result(row, uuid) == "on" {
				on = append(on, row.uuid)
			}
		}
	}
	return on
}

func (f *fakeLogAPI) matrix(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	only := query.Get("receiver_uuid")
	if only != "" && f.receivers[only] == nil {
		f.answer(w, 404, map[string]any{"error": "Log receiver not found"})
		return
	}
	page, _ := strconv.Atoi(query.Get("page"))
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 || limit > 500 {
		f.answer(w, 400, map[string]any{"error": "limit does not have a valid value"})
		return
	}
	rows := []any{}
	for i, row := range f.rows {
		if i < (page-1)*limit || i >= page*limit {
			continue
		}
		cells := map[string]any{"log_storage": map[string]any{"set": row.storage, "result": "on", "automatic": false}}
		for uuid, receiver := range f.receivers {
			if only != "" && uuid != only {
				continue
			}
			cell := map[string]any{"set": "inherit", "result": f.result(row, uuid), "automatic": false}
			if row.level == "workspace" {
				cell["set"] = map[bool]string{true: "on", false: "off"}[receiver.fields["default_on"].(bool)]
			} else if set, ok := row.cells[uuid]; ok {
				cell["set"], cell["automatic"] = set.value, set.automatic
			}
			cells[uuid] = cell
		}
		shown := map[string]any{"level": row.level, "uuid": row.uuid, "name": row.name, "project_uuid": nil, "free": row.free, "cells": cells}
		if row.project != "" {
			shown["project_uuid"] = row.project
		}
		rows = append(rows, shown)
	}
	f.answer(w, 200, map[string]any{"receivers": []any{}, "rows": rows, "pagination": map[string]any{"page": page, "limit": limit, "total": len(f.rows)}})
}

func (f *fakeLogAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	in := map[string]any{}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &in)
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if r.Method != http.MethodGet {
		f.requests = append(f.requests, r.Method+" "+path)
		f.bodies = append(f.bodies, in)
		before := f.workloadsOn()
		defer func() {
			after := f.workloadsOn()
			for _, uuid := range before {
				if !slices.Contains(after, uuid) {
					f.wentOff = append(f.wentOff, uuid)
				}
			}
		}()
	}
	request := r.Method + " " + path
	if f.failNth[request]--; f.failNth[request] == 0 {
		f.answer(w, 422, map[string]any{"error": "refused for the test"})
		return
	}
	if f.refuse != 0 {
		f.answer(w, f.refuse, map[string]any{"error": f.refuseSay})
		return
	}
	switch {
	case path == "log_routing" && r.Method == http.MethodGet:
		f.matrix(w, r)
	case path == "log_routing" && r.Method == http.MethodPut:
		f.route(w, in)
	case path == "log_receivers" && r.Method == http.MethodPost:
		if bad := f.badParams(in); bad != "" {
			f.answer(w, 400, map[string]any{"error": bad})
			return
		}
		uuid := fmt.Sprintf("lr%d", f.created+1)
		receiver := &fakeLogReceiver{fields: map[string]any{
			"uuid": uuid, "kind": "opensearch", "enabled": true, "default_on": true, "sources": []any{"app", "worker", "cron", "http", "lifecycle", "platform"},
			"endpoint": nil, "target_app_uuid": nil, "target_port": nil, "target_scheme": nil, "ca_certificate": nil, "tls_server_name": nil,
		}}
		if details := f.save(receiver, in); details != nil {
			f.answer(w, 422, map[string]any{"error": "Validation failed", "details": details})
			return
		}
		if receiver.credentials == nil {
			receiver.credentials = map[string]any{"type": "none"}
		}
		f.created++
		f.receivers[uuid] = receiver
		for _, row := range f.rows {
			if row.free {
				f.stopFree(row)
			}
		}
		f.answer(w, 201, f.shown(receiver))
	default:
		uuid, ok := strings.CutPrefix(path, "log_receivers/")
		receiver := f.receivers[uuid]
		if !ok || receiver == nil {
			f.answer(w, 404, map[string]any{"error": "Log receiver not found"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			f.answer(w, 200, f.shown(receiver))
		case http.MethodPatch:
			if bad := f.badParams(in); bad != "" {
				f.answer(w, 400, map[string]any{"error": bad})
				return
			}
			if details := f.save(receiver, in); details != nil {
				f.answer(w, 422, map[string]any{"error": "Validation failed", "details": details})
				return
			}
			f.answer(w, 200, f.shown(receiver))
		case http.MethodDelete:
			delete(f.receivers, uuid)
			for _, row := range f.rows {
				delete(row.cells, uuid)
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (f *fakeLogAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakeLogAPI) cell(uuid, receiver string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.rows, func(row *fakeLogRow) bool { return row.uuid == uuid })
	cell, ok := f.rows[i].cells[receiver]
	switch {
	case !ok:
		return "inherit"
	case cell.automatic:
		return cell.value + " automatic"
	}
	return cell.value
}
