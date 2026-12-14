// Package telegram implements the Telegram Bot API transport adapter.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/takshibayev-r/gamarjoba/internal/filesource"
)

const defaultBaseURL = "https://api.telegram.org"

// API is the subset used by the sequential poller.
type API interface {
	Check(ctx context.Context) error
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error)
	SendMessage(ctx context.Context, chatID int64, text string) error
}

// Client is a minimal HTTP client for the required Telegram Bot API methods.
type Client struct {
	token      string
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a Telegram Bot API client. The token remains private to the adapter.
func NewClient(token string, requestTimeout time.Duration) *Client {
	return &Client{
		token:   token,
		baseURL: defaultBaseURL,
		httpClient: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(request *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many Telegram redirects")
				}
				if len(via) > 0 &&
					(request.URL.Scheme != via[0].URL.Scheme || request.URL.Host != via[0].URL.Host) {
					return errors.New("cross-origin Telegram redirect refused")
				}
				request.Header.Del("Referer")
				return nil
			},
		},
	}
}

// Download streams a Telegram file through a bounded reader. Download URLs,
// which contain the bot token, never leave this adapter or appear in errors.
func (c *Client) Download(
	ctx context.Context,
	fileID string,
	destination io.Writer,
	maxBytes int64,
) (int64, error) {
	var file File
	if err := c.call(ctx, "getFile", getFileRequest{FileID: fileID}, &file); err != nil {
		return 0, err
	}
	cleanPath := path.Clean(strings.TrimSpace(file.Path))
	if cleanPath == "." || strings.HasPrefix(cleanPath, "../") || strings.HasPrefix(cleanPath, "/") {
		return 0, errors.New("Telegram returned an invalid file path")
	}

	downloadURL := fmt.Sprintf("%s/file/bot%s/%s", c.baseURL, c.token, cleanPath)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return 0, errors.New("create Telegram file request")
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return 0, errors.New("Telegram file download is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return 0, &APIError{Code: response.StatusCode}
	}

	written, err := io.Copy(destination, io.LimitReader(response.Body, maxBytes+1))
	if written > maxBytes {
		return written, filesource.ErrTooLarge
	}
	if err != nil {
		return written, errors.New("read Telegram file")
	}
	return written, nil
}

// Check validates connectivity and the bot token through getMe.
func (c *Client) Check(ctx context.Context) error {
	var bot User
	return c.call(ctx, "getMe", struct{}{}, &bot)
}

// GetUpdates performs one long-polling request for message updates only.
func (c *Client) GetUpdates(
	ctx context.Context,
	offset int64,
	timeout time.Duration,
) ([]Update, error) {
	timeoutSeconds := int(timeout / time.Second)
	if timeoutSeconds < 1 {
		timeoutSeconds = 1
	}

	request := getUpdatesRequest{
		Offset:         offset,
		Limit:          100,
		Timeout:        timeoutSeconds,
		AllowedUpdates: []string{"message"},
	}
	var updates []Update
	if err := c.call(ctx, "getUpdates", request, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends one plain-text response.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) error {
	request := sendMessageRequest{
		ChatID: chatID,
		Text:   text,
	}
	var message Message
	return c.call(ctx, "sendMessage", request, &message)
}

func (c *Client) call(ctx context.Context, method string, request, result any) error {
	body, err := json.Marshal(request)
	if err != nil {
		return errors.New("encode Telegram API request")
	}

	url := fmt.Sprintf("%s/bot%s/%s", c.baseURL, c.token, method)
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return errors.New("create Telegram API request")
	}
	httpRequest.Header.Set("Content-Type", "application/json")

	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		return errors.New("Telegram API is unavailable")
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return errors.New("read Telegram API response")
	}

	var envelope apiResponse
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return errors.New("decode Telegram API response")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices || !envelope.OK {
		return &APIError{Code: envelope.ErrorCode}
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return errors.New("decode Telegram API result")
	}
	return nil
}

// APIError intentionally excludes request URLs, response bodies, and tokens.
type APIError struct {
	Code int
}

func (e *APIError) Error() string {
	if e.Code == 0 {
		return "Telegram API request failed"
	}
	return fmt.Sprintf("Telegram API request failed with code %d", e.Code)
}

type apiResponse struct {
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result"`
	ErrorCode int             `json:"error_code"`
}

type getUpdatesRequest struct {
	Offset         int64    `json:"offset"`
	Limit          int      `json:"limit"`
	Timeout        int      `json:"timeout"`
	AllowedUpdates []string `json:"allowed_updates"`
}

type sendMessageRequest struct {
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
}

type getFileRequest struct {
	FileID string `json:"file_id"`
}

// Update is the adapter-local Telegram API update representation.
type Update struct {
	ID      int64    `json:"update_id"`
	Message *Message `json:"message,omitempty"`
}

// Message is the adapter-local Telegram message representation.
type Message struct {
	From     *User     `json:"from,omitempty"`
	Chat     Chat      `json:"chat"`
	Text     string    `json:"text,omitempty"`
	Document *Document `json:"document,omitempty"`
}

type Document struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id,omitempty"`
	FileName     string `json:"file_name,omitempty"`
	MIMEType     string `json:"mime_type,omitempty"`
	FileSize     int64  `json:"file_size,omitempty"`
}

type File struct {
	Path string `json:"file_path"`
}

// User is adapter-local Telegram identity metadata.
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username,omitempty"`
	FirstName    string `json:"first_name,omitempty"`
	LastName     string `json:"last_name,omitempty"`
	LanguageCode string `json:"language_code,omitempty"`
}

// Chat is the adapter-local Telegram chat representation.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}
