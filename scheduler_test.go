package main

import "testing"

func TestRetryableResult(t *testing.T) {
	retryable := []string{"INACTIVE", "NETWORK", "ERROR", "PENDING"}
	for _, r := range retryable {
		if !retryableResult(r) {
			t.Fatalf("%s 应可自动重试", r)
		}
	}
	for _, r := range []string{"CLAIMED", "ALREADY", "NO_AUTH", "NO_SESSION"} {
		if retryableResult(r) {
			t.Fatalf("%s 不应自动重试", r)
		}
	}
}

func TestLatestRecordsByAccount(t *testing.T) {
	records := []SigninRecord{
		{AccountID: "a", Result: "ALREADY"},
		{AccountID: "b", Result: "CLAIMED"},
		{AccountID: "a", Result: "INACTIVE"},
	}
	got := latestRecordsByAccount(records)
	if got["a"].Result != "ALREADY" {
		t.Fatalf("应保留最新记录，实际 %s", got["a"].Result)
	}
	if got["b"].Result != "CLAIMED" {
		t.Fatalf("b 记录错误：%s", got["b"].Result)
	}
}
