package email

import (
	"strings"
	"testing"
	"time"
)

func items() []DigestItem {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	return []DigestItem{
		{RunnerID: 7, RunnerDescription: "build-box", InsightType: "idle", Severity: "warning", Description: "Runner idle for 3 days", DetectedAt: at, URL: "https://grm.example.com/runners/7"},
		{RunnerID: 9, RunnerDescription: "gpu-box", InsightType: "failing", Severity: "critical", Description: "Failure rate 80%", DetectedAt: at, URL: "https://grm.example.com/runners/9"},
	}
}

func TestRenderDigest(t *testing.T) {
	m, err := RenderDigest("https://grm.example.com/", items())
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "GRM alerts: 2 new issue(s)" {
		t.Errorf("Subject = %q", m.Subject)
	}
	for _, want := range []string{"Runner idle for 3 days", "Failure rate 80%", "https://grm.example.com/runners/7"} {
		if !strings.Contains(m.TextBody, want) {
			t.Errorf("text body missing %q:\n%s", want, m.TextBody)
		}
	}
	if !strings.Contains(m.HTMLBody, "https://grm.example.com/runners/9") {
		t.Errorf("html body missing link:\n%s", m.HTMLBody)
	}
}

func TestRenderDigest_BuildsURLWhenEmpty(t *testing.T) {
	it := items()
	it[0].URL = ""
	m, err := RenderDigest("https://grm.example.com/", it)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.TextBody, "https://grm.example.com/runners/7") {
		t.Errorf("URL not derived from baseURL:\n%s", m.TextBody)
	}
	if strings.Contains(m.TextBody, "com//runners") {
		t.Errorf("double slash in URL:\n%s", m.TextBody)
	}
}

func TestDigest_SubjectConstant_HTMLEscaped(t *testing.T) {
	it := items()[:1]
	it[0].Description = "<script>\nBcc: x"
	m, err := RenderDigest("https://grm.example.com", it)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "GRM alerts: 1 new issue(s)" {
		t.Errorf("Subject = %q", m.Subject)
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		t.Error("subject contains a line break")
	}
	if !strings.Contains(m.HTMLBody, "&lt;script&gt;") || strings.Contains(m.HTMLBody, "<script>") {
		t.Errorf("html body not escaped:\n%s", m.HTMLBody)
	}
}
