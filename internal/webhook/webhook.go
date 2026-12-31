package webhook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

const googleChat = "chat.googleapis.com"

const sendTimeout = 15 * time.Second

// GoogleChatSteps are the steps to a webhook, which Google Chat's phone app lacks.
var GoogleChatSteps = []string{
	"Open chat.google.com in a browser, and a space there. You can create one just for you",
	"Click the arrow next to the space's name, then Apps & integrations",
	"Click Add webhooks, give it a name and save",
	"Click More next to it, then Copy link",
}

var errAddress = errors.New("a webhook needs an address that starts with https://")

// parseAddress and Send leave the address out of their errors: it holds the key.
func parseAddress(address string) (*url.URL, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return nil, errAddress
	}
	ip := net.ParseIP(parsed.Hostname())
	isLocal := parsed.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !isLocal) {
		return nil, errAddress
	}
	return parsed, nil
}

// destination asks Google Chat, which ignores the thread otherwise, to use it.
func (m Message) destination(webhook *url.URL) string {
	if webhook.Hostname() != googleChat || m.Thread == "" {
		return webhook.String()
	}
	threaded := *webhook
	query := threaded.Query()
	query.Set("messageReplyOption", "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD")
	threaded.RawQuery = query.Encode()
	return threaded.String()
}

// Send posts the message without following redirects.
func Send(address string, message Message) error {
	webhook, err := parseAddress(address)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(message.payloadFor(webhook.Hostname())); err != nil {
		return err
	}
	client := &http.Client{
		Timeout: sendTimeout,
		// The process default transport stays local-only.
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Post(message.destination(webhook), "application/json; charset=UTF-8", bytes.NewReader(bytes.TrimSpace(body.Bytes())))
	if err != nil {
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err
		}
		return fmt.Errorf("could not reach %s: %w", webhook.Hostname(), err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("%s refused the message: %s", webhook.Hostname(), response.Status)
	}
	return nil
}

// Host names the webhook without its key.
func Host(address string) string {
	webhook, err := parseAddress(address)
	if err != nil {
		return ""
	}
	return webhook.Hostname()
}
