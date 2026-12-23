//go:build windows || (darwin && cgo)

package main

import "strings"

func promptEndUserApproval(req approvalRequest) string {
	decision, approver := approveForConsoleUser(req, showApprovalPrompt, screenUser)
	approverScreen = approver
	if approver != "" {
		if _, acct, ok := strings.Cut(approver, ":"); ok && acct != "" {
			setApproverAccount(acct)
		} else {
			setApproverAccount(sessionAccount())
		}
	}
	return decision
}
