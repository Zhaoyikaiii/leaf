package model_test

import (
	"testing"
	"time"

	"theforest/cli/internal/model"
)

func TestWorkflowDateFromMarkdown(t *testing.T) {
	const day = "2026-01-07"
	for _, tc := range []struct {
		kind    model.NodeKind
		heading string
		summary string
	}{
		{model.NodeKindHandoff, "Handoff time · " + day, ""},
		{model.NodeKindHandoff, "交接时间 · " + day, ""},
		{model.NodeKindApproval, "Approval decision · " + day, ""},
		{model.NodeKindApproval, "审批记录 · " + day, ""},
		{model.NodeKindApproval, "Approval resubmitted · " + day, ""},
		{model.NodeKindApproval, "重新提交审批 · " + day, ""},
		{model.NodeKindApproval, "", "Submitted at: " + day},
		{model.NodeKindApproval, "", "提交时间：" + day},
	} {
		headings := []model.HeadingSummary{{Level: 2, Text: tc.heading}}
		got := model.WorkflowDate(tc.kind, nil, nil, headings, tc.summary)
		if got.Format(time.DateOnly) != day {
			t.Errorf("WorkflowDate(%q, %q, %q) = %v, want %s", tc.kind, tc.heading, tc.summary, got, day)
		}
	}
}
