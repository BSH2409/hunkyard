package webhook

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const secretPath = "/v1/spaces/A/messages?key=fixture-key&token=fixture-token"

func TestParseReadsATitleAndSections(t *testing.T) {
	message, err := Parse(Waiting, "\nWhich database?\n\n## What I need\nPick one.\n\n## Options\n- **Postgres**\n- Redis\n\n## Empty\n")
	if err != nil || message.Title != "Which database?" || !slices.Equal(message.Sections, []Section{{"What I need", "Pick one."}, {"Options", "- **Postgres**\n- Redis"}}) {
		t.Fatalf("message = %+v, %v", message, err)
	}
	if message, err := Parse(Done, "# Ready\nNo heading\n```\n## in code\n```"); err != nil || message.Title != "Ready" || !slices.Equal(message.Sections, []Section{{"", "No heading\n```\n## in code\n```"}}) {
		t.Errorf("message = %+v, %v", message, err)
	}
	if message, err := Parse(Done, "Only a title"); err != nil || message.Sections != nil {
		t.Errorf("message = %+v, %v", message, err)
	}
	for text, kind := range map[string]Kind{"\n": Done, "Title": "urgent"} {
		if _, err := Parse(kind, text); err == nil {
			t.Errorf("%q as %q was accepted", text, kind)
		}
	}
}

func TestParseRedactsCredentialsAndCutsLongMessages(t *testing.T) {
	message, err := Parse(Failed, "Login failed with token=abcdefghijklmnop\n\npassword: abcdefghijklmnop\n"+strings.Repeat("é", 5000))
	if err != nil {
		t.Fatal(err)
	}
	text := message.Sections[0].Text
	if strings.Contains(message.Title+text, "abcdefghijklmnop") {
		t.Errorf("credentials in %q", message.Title)
	}
	if got := utf8.RuneCountInString(text); got != bodyLimit || !strings.HasSuffix(text, "…") {
		t.Errorf("%d characters", got)
	}
}

func TestGoogleChatGetsACompactCard(t *testing.T) {
	message := Message{Kind: Waiting, Title: "Is a<b?", Project: "shop", Branch: "x&y", Sections: []Section{{"What I need", "Pick **one**"}, {"Options", "- Postgres\n- Redis"}, {"", "Loose text"}}}
	encoded, err := json.Marshal(message.payloadFor("chat.googleapis.com"))
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		FallbackText string
		CardsV2      []struct {
			Card struct {
				Sections []struct {
					Widgets []struct {
						DecoratedText struct {
							Text      string
							WrapText  bool
							StartIcon struct{ MaterialIcon struct{ Name string } }
						}
						TextParagraph struct{ Text, TextSyntax string }
					}
				}
			}
		}
	}
	if err := json.Unmarshal(encoded, &sent); err != nil {
		t.Fatal(err)
	}
	sections := sent.CardsV2[0].Card.Sections
	if sent.FallbackText != "Needs your answer: Is a<b?" || len(sections) != 1 {
		t.Fatalf("sent %s", encoded)
	}
	heading := sections[0].Widgets[0].DecoratedText
	if want := `<b>Is a&lt;b?</b><br><font color="#b06000">Needs your answer</font> · shop · x&amp;y`; heading.Text != want || !heading.WrapText || heading.StartIcon.MaterialIcon.Name != "help" {
		t.Errorf("heading = %+v", heading)
	}
	var texts []string
	for _, widget := range sections[0].Widgets[1:] {
		if widget.TextParagraph.TextSyntax != "MARKDOWN" {
			t.Errorf("widget = %+v", widget)
		}
		texts = append(texts, widget.TextParagraph.Text)
	}
	if want := []string{"**What I need:** Pick **one**", "**Options**\n- Postgres\n- Redis", "Loose text"}; !slices.Equal(texts, want) {
		t.Errorf("texts = %q", texts)
	}
}

func TestGoogleChatKeepsASessionInOneThread(t *testing.T) {
	webhook, err := parseAddress("https://chat.googleapis.com" + secretPath)
	if err != nil {
		t.Fatal(err)
	}
	message := Message{Kind: Done, Title: "Ready", Thread: "session-1"}
	encoded, err := json.Marshal(message.payloadFor(webhook.Hostname()))
	if err != nil || !strings.Contains(string(encoded), `"thread":{"threadKey":"session-1"}`) {
		t.Errorf("sent %s, %v", encoded, err)
	}
	posted, err := url.Parse(message.destination(webhook))
	if err != nil {
		t.Fatal(err)
	}
	query := posted.Query()
	if query.Get("messageReplyOption") != "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD" || query.Get("key") != "fixture-key" || query.Get("token") != "fixture-token" {
		t.Errorf("query = %v", query)
	}
	message.Thread = ""
	if encoded, _ = json.Marshal(message.payloadFor(webhook.Hostname())); strings.Contains(string(encoded), "thread") || message.destination(webhook) != webhook.String() {
		t.Errorf("a message without a session: %s", encoded)
	}
}

func TestSendPostsTextToOtherAddresses(t *testing.T) {
	var body, contentType string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body, contentType = string(data), r.Header.Get("Content-Type")
	}))
	defer server.Close()
	if err := Send(server.URL, Message{Kind: Done, Title: "Export ready", Project: "shop", Sections: []Section{{"Result", "All tests pass"}, {"Next step", "Review it"}}}); err != nil {
		t.Fatal(err)
	}
	if want := `{"text":"Finished: Export ready\nshop\n\nResult: All tests pass\nNext step: Review it"}`; body != want || !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("sent %s as %s", body, contentType)
	}
}

func TestFailuresNeverShowTheAddress(t *testing.T) {
	elsewhere := 0
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer target.Close()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer refusing.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	closed := httptest.NewServer(nil)
	closed.Close()
	for server, reason := range map[string]string{refusing.URL: "403", redirecting.URL: "307", closed.URL: "could not reach"} {
		err := Send(server+secretPath, Message{Kind: Done, Title: "x"})
		if err == nil || !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), "fixture") {
			t.Errorf("err = %v, want %s", err, reason)
		}
	}
	if elsewhere != 0 {
		t.Error("the message followed a redirect")
	}
}

func TestParseAddress(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://chat.googleapis.com" + secretPath: true,
		"http://localhost:8080/hook":               true,
		"http://chat.googleapis.com" + secretPath:  false,
		"https://user:pass@example.com/fixture":    false,
		"chat.googleapis.com/fixture":              false,
		"https://":                                 false,
		"https://example.com/%zzfixture":           false,
		"file:///etc/fixture":                      false,
	} {
		_, err := parseAddress(address)
		if (err == nil) != ok || err != nil && (!errors.Is(err, errAddress) || strings.Contains(err.Error(), "fixture")) {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func linkedMessage(title string) Message {
	return Message{
		Status:   Status{Label: "Ready to approve", Color: "#188038", Icon: "check_circle"},
		Title:    title,
		Link:     "https://github.com/example/shop/pull/101",
		Project:  "example/shop",
		Sections: []Section{{"Review", "Nothing blocks it."}},
	}
}

func TestALinkedMessageHasItsTitleAboveTheCard(t *testing.T) {
	encoded, err := json.Marshal(linkedMessage("#101 Add delivery transport").payloadFor("chat.googleapis.com"))
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Text, FallbackText string
		CardsV2            []struct {
			Card struct {
				Sections []struct {
					Widgets []struct {
						DecoratedText struct {
							Text      string
							StartIcon struct{ MaterialIcon struct{ Name string } }
							Button    struct {
								Type, AltText string
								Icon          struct{ IconURL string }
								OnClick       struct{ OpenLink struct{ URL string } }
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(encoded, &sent); err != nil {
		t.Fatal(err)
	}
	if want := "<https://github.com/example/shop/pull/101|#101 Add delivery transport>"; sent.Text != want {
		t.Errorf("text = %q", sent.Text)
	}
	if want := "Ready to approve: #101 Add delivery transport"; sent.FallbackText != want {
		t.Errorf("fallback = %q", sent.FallbackText)
	}
	heading := sent.CardsV2[0].Card.Sections[0].Widgets[0].DecoratedText
	if want := `<b><font color="#188038">Ready to approve</font></b><br>example/shop`; heading.Text != want || heading.StartIcon.MaterialIcon.Name != "check_circle" {
		t.Errorf("heading = %+v", heading)
	}
	button := heading.Button
	if button.Type != "OUTLINED" || button.AltText != "Open on GitHub" || button.OnClick.OpenLink.URL != "https://github.com/example/shop/pull/101" || button.Icon.IconURL != gitHubLogo {
		t.Errorf("button = %+v", button)
	}
}

func TestATitleCannotChangeTheLink(t *testing.T) {
	text := linkedMessage("a|b> <https://evil.example|x>\nnext").payloadFor("chat.googleapis.com")["text"].(string)
	for _, mark := range []string{"<", ">", "|"} {
		if strings.Count(text, mark) != 1 {
			t.Errorf("%q has more than one %s", text, mark)
		}
	}
	if strings.Contains(text, "\n") {
		t.Errorf("%q has a line break", text)
	}
}

func TestOtherWebhooksGetTheAddress(t *testing.T) {
	text := linkedMessage("#101 Add delivery transport").payloadFor("example.com")["text"].(string)
	if want := "Ready to approve: #101 Add delivery transport\nhttps://github.com/example/shop/pull/101\nexample/shop\n\n"; !strings.HasPrefix(text, want) {
		t.Errorf("text = %q", text)
	}
}
