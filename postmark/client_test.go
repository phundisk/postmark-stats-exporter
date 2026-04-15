package postmark

import (
	"encoding/json"
	"testing"
)

func TestListServersResponse(t *testing.T) {
	const raw = `{"TotalCount":1,"Servers":[{"ID":42,"Name":"prod","ApiTokens":["tok"]}]}`
	var r listServersResponse
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Servers) != 1 || r.Servers[0].ID != 42 || r.Servers[0].ApiTokens[0] != "tok" {
		t.Fatalf("unexpected: %+v", r)
	}
}

func TestOutboundOverview(t *testing.T) {
	const raw = `{"Sent":10,"Bounced":1,"SMTPApiErrors":0,"BounceRate":10.5,"SpamComplaints":0,"SpamComplaintsRate":0,"Opens":3,"UniqueOpens":2,"TotalClicks":1,"UniqueLinksClicked":1,"TotalTrackedLinksSent":5,"Tracked":4,"WithLinkTracking":2,"WithOpenTracking":2,"WithClientRecorded":0,"WithPlatformRecorded":0}`
	var o OutboundOverview
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatal(err)
	}
	if o.Sent != 10 || o.BounceRate != 10.5 {
		t.Fatalf("unexpected: %+v", o)
	}
}
