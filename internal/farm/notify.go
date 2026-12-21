package farm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alexcolls/claudia/internal/store"
)

// Pages of the web UI that alerts link to.
func agentPath(id int64) string    { return fmt.Sprintf("#/agents/%d", id) }
func approvalPath(id int64) string { return fmt.Sprintf("#/approvals/%d", id) }
func taskPath(id int64) string     { return fmt.Sprintf("#/queue/%d", id) }

// notify posts to the owner's webhook, if there is one. Never blocks the caller.
func (f *Farm) notify(title, text, path string) {
	hook := f.store.Setting(store.SettingWebhookURL)
	if hook == "" {
		return
	}
	link := ""
	if base := strings.TrimRight(f.cfg.PublicURL, "/"); base != "" {
		link = base + "/" + path
	}
	go func() {
		if err := postWebhook(hook, title, text, link); err != nil {
			log.Printf("webhook: %v", err)
		}
	}()
}

// postWebhook sends one alert. The URL can hold a secret, so no error includes it.
func postWebhook(hook, title, text, link string) error {
	req, err := webhookRequest(hook, title, text, link)
	if err != nil {
		return errors.New("the webhook URL isn't valid")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err // url.Error's message includes the URL
		}
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// webhookRequest words an alert the way the service behind the URL expects.
func webhookRequest(hook, title, text, link string) (*http.Request, error) {
	u, err := url.Parse(hook)
	if err != nil {
		return nil, err
	}
	if strings.Contains(u.Host, "ntfy") {
		req, err := http.NewRequest(http.MethodPost, hook, strings.NewReader(text))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Title", title)
		if link != "" {
			req.Header.Set("Click", link)
		}
		return req, nil
	}

	msg := title + ": " + text
	if link != "" {
		msg += "\n" + link
	}
	// Slack reads text and Discord reads content. Each gets only its own field, and
	// anything else gets both.
	body := map[string]string{"text": msg, "content": msg}
	switch {
	case strings.HasSuffix(u.Host, "slack.com"):
		delete(body, "content")
	case strings.HasSuffix(u.Host, "discord.com"), strings.HasSuffix(u.Host, "discordapp.com"):
		delete(body, "text")
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, hook, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}
