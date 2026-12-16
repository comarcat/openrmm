//go:build !windows && !linux && !darwin

package main

func promptEndUserApproval(_ approvalRequest) string {
	return "denied"
}
