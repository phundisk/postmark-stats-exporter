package postmark

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const apiBase = "https://api.postmarkapp.com"

// Client calls Postmark HTTP APIs.
type Client struct {
	httpClient *http.Client
}

// NewClient returns a Client with the given timeout.
func NewClient(timeout time.Duration) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: timeout},
	}
}

// Server is a Postmark server from the account API.
type Server struct {
	ID        int64    `json:"ID"`
	Name      string   `json:"Name"`
	ApiTokens []string `json:"ApiTokens"`
}

type listServersResponse struct {
	TotalCount int      `json:"TotalCount"`
	Servers    []Server `json:"Servers"`
}

// ListServers returns all servers for the account (paginated).
func (c *Client) ListServers(ctx context.Context, accountToken string) ([]Server, error) {
	const pageSize = 100
	var all []Server
	offset := 0
	for {
		u, err := url.Parse(apiBase + "/servers")
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("count", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		u.RawQuery = q.Encode()

		var resp listServersResponse
		if err := c.getJSON(ctx, u.String(), accountToken, accountAuth, &resp); err != nil {
			return nil, err
		}
		if len(resp.Servers) == 0 {
			break
		}
		all = append(all, resp.Servers...)
		if len(resp.Servers) < pageSize {
			break
		}
		offset += pageSize
	}
	return all, nil
}

// MessageStream is an outbound-capable stream listing entry.
type MessageStream struct {
	ID         string  `json:"ID"`
	Name       string  `json:"Name"`
	ArchivedAt *string `json:"ArchivedAt"`
}

type listStreamsResponse struct {
	MessageStreams []MessageStream `json:"MessageStreams"`
	TotalCount     int             `json:"TotalCount"`
}

// ListMessageStreams lists message streams for a server.
func (c *Client) ListMessageStreams(ctx context.Context, serverToken string) ([]MessageStream, error) {
	u := apiBase + "/message-streams?MessageStreamType=all&IncludeArchivedStreams=false"
	var resp listStreamsResponse
	if err := c.getJSON(ctx, u, serverToken, serverAuth, &resp); err != nil {
		return nil, err
	}
	return resp.MessageStreams, nil
}

// OutboundOverview is the response from GET /stats/outbound.
type OutboundOverview struct {
	Sent                   int     `json:"Sent"`
	Bounced                int     `json:"Bounced"`
	SMTPApiErrors          int     `json:"SMTPApiErrors"`
	BounceRate             float64 `json:"BounceRate"`
	SpamComplaints         int     `json:"SpamComplaints"`
	SpamComplaintsRate     float64 `json:"SpamComplaintsRate"`
	Opens                  int     `json:"Opens"`
	UniqueOpens            int     `json:"UniqueOpens"`
	TotalClicks            int     `json:"TotalClicks"`
	UniqueLinksClicked     int     `json:"UniqueLinksClicked"`
	TotalTrackedLinksSent  int     `json:"TotalTrackedLinksSent"`
	Tracked                int     `json:"Tracked"`
	WithLinkTracking       int     `json:"WithLinkTracking"`
	WithOpenTracking       int     `json:"WithOpenTracking"`
	WithClientRecorded     int     `json:"WithClientRecorded"`
	WithPlatformRecorded   int     `json:"WithPlatformRecorded"`
}

// GetOutboundStats fetches outbound overview stats for a message stream and date range (YYYY-MM-DD, America/New_York per Postmark).
func (c *Client) GetOutboundStats(ctx context.Context, serverToken, messageStreamID, fromDate, toDate string) (*OutboundOverview, error) {
	u, err := url.Parse(apiBase + "/stats/outbound")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("fromdate", fromDate)
	q.Set("todate", toDate)
	if messageStreamID != "" {
		q.Set("messagestream", messageStreamID)
	}
	u.RawQuery = q.Encode()

	var overview OutboundOverview
	if err := c.getJSON(ctx, u.String(), serverToken, serverAuth, &overview); err != nil {
		return nil, err
	}
	return &overview, nil
}

type authKind int

const (
	accountAuth authKind = iota
	serverAuth
)

func (c *Client) getJSON(ctx context.Context, reqURL, token string, kind authKind, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	switch kind {
	case accountAuth:
		req.Header.Set("X-Postmark-Account-Token", token)
	case serverAuth:
		req.Header.Set("X-Postmark-Server-Token", token)
	default:
		return fmt.Errorf("unknown auth kind")
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var apiErr struct {
			ErrorCode int    `json:"ErrorCode"`
			Message   string `json:"Message"`
		}
		_ = json.Unmarshal(body, &apiErr)
		msg := strings.TrimSpace(apiErr.Message)
		if msg == "" {
			msg = string(body)
		}
		return fmt.Errorf("postmark API %s: %d %s", reqURL, res.StatusCode, msg)
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// ServerToken returns the first API token for server-scoped calls.
func ServerToken(s Server) (string, error) {
	if len(s.ApiTokens) == 0 {
		return "", fmt.Errorf("server %d (%q) has no API tokens", s.ID, s.Name)
	}
	return s.ApiTokens[0], nil
}
