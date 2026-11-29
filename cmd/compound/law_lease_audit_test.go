package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (c *clawCase) leaseAuditBefore(home string, before map[string]clawEntry) map[string][]byte {
	c.t.Helper()
	records := make(map[string][]byte)
	for name, entry := range before {
		dir := filepath.ToSlash(filepath.Dir(name))
		if entry.mode.IsRegular() && (filepath.ToSlash(name) == "events/work.jsonl" ||
			((dir == "events/segments/action" || dir == "events/segments/policy") && filepath.Ext(name) == ".jsonl")) {
			data, err := os.ReadFile(filepath.Join(home, name))
			if err != nil {
				c.fail("read existing audit file %s: %v", name, err)
			}
			records[name] = data
		}
	}
	return records
}

func (c *clawCase) expectLeaseDenial(home string, before map[string]clawEntry, audit map[string][]byte, args []string, code int, out string, verb, id, actor string) {
	c.t.Helper()
	if code != 1 || !strings.Contains(out, "held by") {
		c.fail("%q exit=%d must refuse a foreign lease holder\n%s", args, code, out)
	}
	after := c.snapshot(home)
	readAppend := func(name string, value any) {
		c.t.Helper()
		previous, exists := before[name]
		entry := after[name]
		if !entry.mode.IsRegular() || (exists && entry.mode != previous.mode) {
			c.fail("invalid mode for audit append to %s: before=%v after=%v", name, previous.mode, entry.mode)
		}
		data, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			c.fail("read audit append to %s: %v", name, err)
		}
		suffix, appended := bytes.CutPrefix(data, audit[name])
		if !appended || bytes.Count(suffix, []byte{'\n'}) != 1 || !bytes.HasSuffix(suffix, []byte{'\n'}) {
			c.fail("lease refusal must append exactly one record to %s without editing earlier records", name)
		}
		if err := json.Unmarshal(suffix, value); err != nil {
			c.fail("decode lease refusal in %s: %v", name, err)
		}
		if exists {
			after[name] = previous
		} else {
			delete(after, name)
		}
	}
	var event struct {
		WorkID   string `json:"work_id"`
		From     string
		To       string
		By       string
		Note     string
		Attached []string
	}
	readAppend(filepath.Join("events", "work.jsonl"), &event)
	if event.WorkID != id || event.By != actor || event.From == "" || event.To != event.From || !strings.HasPrefix(event.Note, verb+" refused: ") {
		c.fail("wrong lease refusal lifecycle record: %+v", event)
	}
	readSegment := func(family string, value any) {
		c.t.Helper()
		dir := filepath.Join("events", "segments", family)
		var segment string
		for name, entry := range after {
			if filepath.Dir(name) != dir || filepath.Ext(name) != ".jsonl" || entry == before[name] {
				continue
			}
			if segment != "" {
				c.fail("lease refusal changed more than one %s segment: %s and %s", family, segment, name)
			}
			segment = name
		}
		if _, err := time.Parse(time.DateOnly, strings.TrimSuffix(filepath.Base(segment), ".jsonl")); err != nil {
			c.fail("lease refusal did not append to one dated %s segment: %q", family, segment)
		}
		readAppend(segment, value)
	}
	var action struct {
		ID     string
		Record struct{ Action string }
	}
	var policy struct {
		ID     string
		Record struct{ Outcome string }
	}
	readSegment("action", &action)
	readSegment("policy", &policy)
	if action.Record.Action != verb+"_denied_not_lease_holder" || policy.Record.Outcome != "deny" || !slices.Equal(event.Attached, []string{action.ID, policy.ID}) {
		c.fail("lease refusal records not linked to the denied transition: action=%+v policy=%+v event=%+v", action, policy, event)
	}
	if diff := clawChanges(before, after); len(diff) != 0 {
		c.fail("%q changed home outside its lease-denial audit appends: %v", args, diff)
	}
}
