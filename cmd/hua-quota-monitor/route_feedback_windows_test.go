package main

import (
	"strings"
	"testing"
)

func TestTrayRouteFeedback(t *testing.T) {
	var bar widgetWindow
	bar.model.Title = "37%"
	rows := []routeEntry{
		{ID: 2, Status: "处理中", Accounts: []string{"甲 (429)", "乙"}, Strategy: "轮询"},
		{ID: 1, Status: "处理中", Accounts: []string{"丙"}},
	}
	bar.model.Panel.Routes = rows
	bar.routeFeedback()
	if bar.caption() != "37%  → 乙 +1" || !strings.Contains(bar.routeTip, "轮询") {
		t.Fatal(bar.caption(), bar.routeTip)
	}
	rows[0].Status = "HTTP 200"
	rows[0].Code = 200
	bar.routeFeedback()
	if bar.caption() != "37%  → 丙" {
		t.Fatal(bar.caption())
	}
	rows[1].Status = "已中断 · 4s"
	rows[1].Code = 200
	rows[1].Accounts[0] = "丙 (200)"
	bar.routeFeedback()
	if bar.caption() != "37%  ! 丙" || bar.finishedAt.IsZero() {
		t.Fatal(bar.caption())
	}
	rows[0].ID = 3
	rows[0].Status = "处理中"
	bar.routeFeedback()
	if !bar.finishedAt.IsZero() || bar.caption() != "37%  → 乙" {
		t.Fatal(bar.caption())
	}
	rows[0].Status = "HTTP 200"
	bar.routeFeedback()
	if bar.caption() != "37%  ✓ 乙" {
		t.Fatal(bar.caption())
	}
}
