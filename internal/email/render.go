package email

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"
	"time"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

var (
	textTmpl = texttemplate.Must(texttemplate.ParseFS(templateFS, "templates/digest.txt.tmpl"))
	htmlTmpl = htmltemplate.Must(htmltemplate.ParseFS(templateFS, "templates/digest.html.tmpl"))
)

// DigestItem is one new insight in a digest.
type DigestItem struct {
	RunnerID          uint64
	RunnerDescription string
	InsightType       string
	Severity          string
	Description       string
	DetectedAt        time.Time
	URL               string
}

type digestData struct {
	Count int
	Items []DigestItem
}

// RenderDigest renders the alert digest. The subject is fixed text; item
// fields appear only in the bodies (escaped by html/template for HTML). An
// empty item URL becomes baseURL + "/runners/<id>". To is left for the caller.
func RenderDigest(baseURL string, items []DigestItem) (Message, error) {
	base := strings.TrimRight(baseURL, "/")
	data := digestData{Count: len(items), Items: make([]DigestItem, len(items))}
	for i, it := range items {
		if it.URL == "" {
			it.URL = fmt.Sprintf("%s/runners/%d", base, it.RunnerID)
		}
		data.Items[i] = it
	}
	var text, html bytes.Buffer
	if err := textTmpl.Execute(&text, data); err != nil {
		return Message{}, fmt.Errorf("email: render text: %w", err)
	}
	if err := htmlTmpl.Execute(&html, data); err != nil {
		return Message{}, fmt.Errorf("email: render html: %w", err)
	}
	return Message{
		Subject:  fmt.Sprintf("GRM alerts: %d new issue(s)", len(items)),
		TextBody: text.String(),
		HTMLBody: html.String(),
	}, nil
}
