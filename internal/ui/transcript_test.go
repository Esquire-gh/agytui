package ui

import (
	"strings"
	"testing"
	"time"
)

func TestRowsFoldRunsOfTools(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkUser, text: "do it"},
		{kind: bkText, text: "working on it"},
		{kind: bkTool, id: "1", toolKind: "read", status: "completed"},
		{kind: bkThought, text: "thinking about the file"},
		{kind: bkTool, id: "2", toolKind: "edit", status: "completed"},
		{kind: bkText, text: "done"},
	}
	rows := m.rows()
	got := []string{}
	for _, r := range rows {
		if r.group {
			got = append(got, "group:"+r.key)
			continue
		}
		got = append(got, r.key)
	}
	want := "b0,b1,group:g2,b5"
	if strings.Join(got, ",") != want {
		t.Fatalf("rows = %v, want %s", got, want)
	}
}

func TestGroupLabelCountsWork(t *testing.T) {
	done := time.Now()
	run := []*block{
		{kind: bkTool, toolKind: "read", status: "completed", ended: done},
		{kind: bkTool, toolKind: "read", status: "completed", ended: done},
		{kind: bkTool, toolKind: "search", status: "completed", ended: done},
	}
	label, active := groupLabel(run)
	if label != "Explored: 2 reads, 1 search" {
		t.Fatalf("label = %q", label)
	}
	if active {
		t.Fatal("finished run reported active")
	}

	run[2].status = "in_progress"
	label, active = groupLabel(run)
	if label != "Exploring: 2 reads, 1 search" || !active {
		t.Fatalf("label = %q active=%v", label, active)
	}
}

func TestGroupLabelForThoughtsOnly(t *testing.T) {
	run := []*block{
		{kind: bkThought, text: "I should read the file first. Then decide."},
		{kind: bkThought, text: "Second thought."},
	}
	label, _ := groupLabel(run)
	if !strings.HasPrefix(label, "Thought: I should read the file first.") {
		t.Fatalf("label = %q", label)
	}
	if !strings.Contains(label, "2 steps") {
		t.Fatalf("label missing step count: %q", label)
	}
}

func TestClickTogglesTheRowUnderIt(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkUser, text: "go"},
		{kind: bkTool, id: "1", title: "Read a.go", toolKind: "read", status: "completed",
			started: time.Now(), ended: time.Now(),
			detail: []detailLine{{kind: "code", text: "line"}}},
	}
	m.width, m.height = 80, 24
	m.layout()
	m.bodyLines()

	// find the screen row of the tool card
	target := -1
	for i, k := range m.screenKeys {
		if k == "b1" {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatal("tool row not found on screen")
	}
	m.handleClick(m.bodyTop + target)
	if !m.blocks[1].expanded {
		t.Fatal("click did not expand the card")
	}
	m.handleClick(m.bodyTop + target)
	if m.blocks[1].expanded {
		t.Fatal("second click did not collapse the card")
	}
}

func TestFocusWalksRowsAndToggles(t *testing.T) {
	m := newFakeModel()
	m.blocks = []*block{
		{kind: bkTool, id: "1", title: "Read a.go", toolKind: "read", status: "completed",
			detail: []detailLine{{kind: "code", text: "line"}}},
		{kind: bkText, text: "then"},
		{kind: bkTool, id: "2", title: "Read b.go", toolKind: "read", status: "completed",
			detail: []detailLine{{kind: "code", text: "line"}}},
	}
	m.width, m.height = 80, 24
	m.layout()
	m.bodyLines()

	if len(m.focusable()) != 2 {
		t.Fatalf("focusable = %v", m.focusable())
	}
	m.focusKey = m.focusable()[0]
	m.moveFocus(1)
	if m.focusKey != m.focusable()[1] {
		t.Fatalf("focus did not move: %q", m.focusKey)
	}
}
