package transloadit_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/transloadit/go-sdk"
)

const warningStatus = `{
	"ok":"ASSEMBLY_COMPLETED",
	"warnings":[
		{"level":"notice","code":"PLAN_MEDIA_TRIM_APPLIED","msg":"Older trim notice"},
		{"level":"notice","code":"PLAN_MEDIA_TRIM_APPLIED","msg":"Trimmed","media_trim_duration_seconds":120.0},
		{"level":"notice","code":"PLAN_MEDIA_TRIM_APPLIED","msg":"Shortened","media_trim_duration_seconds":6e1},
		{"level":"notice","code":"PLAN_MEDIA_TRIM_APPLIED","msg":"Maximum","media_trim_duration_seconds":9007199254740991},
		{"level":"notice","code":"PLAN_WATERMARK_APPLIED","msg":"Watermarked"},
		{"level":"warning","code":"FUTURE_CODE","msg":"Check settings",
		 "action":{"type":"intercom","text":"Help","message":"Ask for help","extra":true}},
		{"level":"warning","msg":"No code"}
	]
}`

func TestAssemblyWarningsRoundTrip(t *testing.T) {
	for _, payload := range []string{warningStatus, `{"ok":"ASSEMBLY_COMPLETED","warnings":[]}`, `{"ok":"ASSEMBLY_COMPLETED"}`} {
		var original map[string]interface{}
		if err := json.Unmarshal([]byte(payload), &original); err != nil {
			t.Fatal(err)
		}
		for _, status := range []interface{}{&transloadit.AssemblyInfo{}, &transloadit.NotificationStatus{}} {
			if err := json.Unmarshal([]byte(payload), status); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]interface{}
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			got, present := result["warnings"]
			if payload == warningStatus {
				if !reflect.DeepEqual(got, original["warnings"]) {
					t.Errorf("%T: warnings changed on round trip: got %v, want %v", status, got, original["warnings"])
				}
			} else if present {
				t.Errorf("%T: expected warnings to be omitted for %s", status, payload)
			}
		}
	}
}

func TestAssemblyWarningFields(t *testing.T) {
	var info transloadit.AssemblyInfo
	var status transloadit.NotificationStatus
	for _, dst := range []interface{}{&info, &status} {
		if err := json.Unmarshal([]byte(warningStatus), dst); err != nil {
			t.Fatal(err)
		}
	}
	limit, minute, maximum := 120.0, 60.0, 9007199254740991.0
	want := []transloadit.AssemblyWarning{
		{Level: "notice", Code: "PLAN_MEDIA_TRIM_APPLIED", Message: "Older trim notice"},
		{Level: "notice", Code: "PLAN_MEDIA_TRIM_APPLIED", Message: "Trimmed", MediaTrimDurationSeconds: &limit},
		{Level: "notice", Code: "PLAN_MEDIA_TRIM_APPLIED", Message: "Shortened", MediaTrimDurationSeconds: &minute},
		{Level: "notice", Code: "PLAN_MEDIA_TRIM_APPLIED", Message: "Maximum", MediaTrimDurationSeconds: &maximum},
		{Level: "notice", Code: "PLAN_WATERMARK_APPLIED", Message: "Watermarked"},
		{Level: "warning", Code: "FUTURE_CODE", Message: "Check settings",
			Action: json.RawMessage(`{"type":"intercom","text":"Help","message":"Ask for help","extra":true}`)},
		{Level: "warning", Message: "No code"},
	}
	if !reflect.DeepEqual(info.Warnings, want) {
		t.Errorf("AssemblyInfo.Warnings = %+v, want %+v", info.Warnings, want)
	}
	if !reflect.DeepEqual(status.Warnings, want) {
		t.Errorf("NotificationStatus.Warnings = %+v, want %+v", status.Warnings, want)
	}
}

func TestAssemblyWarningZeroDuration(t *testing.T) {
	// The schema specifies positive limits, but keep an explicit zero distinct from omission.
	const payload = `{"level":"future","msg":"Limit","media_trim_duration_seconds":0}`
	var w transloadit.AssemblyWarning
	if err := json.Unmarshal([]byte(payload), &w); err != nil {
		t.Fatal(err)
	}
	if w.Level != "future" || w.MediaTrimDurationSeconds == nil || *w.MediaTrimDurationSeconds != 0 {
		t.Errorf("unexpected warning: %+v", w)
	}
}
