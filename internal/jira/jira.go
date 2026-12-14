/*
Copyright © 2018-2026 Jeff Lanzarotta
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

 1. Redistributions of source code must retain the above copyright notice,
    this list of conditions and the following disclaimer.

 2. Redistributions in binary form must reproduce the above copyright notice,
    this list of conditions and the following disclaimer in the documentation
    and/or other materials provided with the distribution.

 3. Neither the name of the copyright holder nor the names of its contributors
    may be used to endorse or promote products derived from this software
    without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE
LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
POSSIBILITY OF SUCH DAMAGE.
*/

package jira

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"khronos/constants"
	"khronos/internal/models"
	"khronos/internal/rest"
	"khronos/internal/util"
	"net/http"
	"strings"
	"time"

	"github.com/agrison/go-commons-lang/stringUtils"
)

var JiraPushUrl string
var JiraLogWorkToTicketUrl string
var JiraWorklogUrl string
var JiraBrowseTicketUrl string

//  {
//    "started": "2026-11-04T09:30:00.000-0500",
//    "timeSpentSeconds": 3600,
//    "comment": {
//      "type": "doc",
//      "version": 1,
//      "content": [
//        { "type": "paragraph", "content": [ { "type": "text", "text": "Logged via Bruno." } ] }
//      ]
//    }
//  }

// Payload is the top-level Jira worklog request body.
type Payload struct {
	Started          string  `json:"started"`          // formatted with JIRATimeLayout
	TimeSpentSeconds int64   `json:"timeSpentSeconds"` // seconds as an integer
	Comment          Comment `json:"comment"`
}

// Comment is the worklog comment in Atlassian Document Format.
type Comment struct {
	Type    string  `json:"type"`    // always "doc"
	Version int     `json:"version"` // usually 1
	Content []Block `json:"content"` // paragraphs, tables, etc.
}

// Block is one block inside the comment, for example a paragraph.
type Block struct {
	Type    string     `json:"type"`              // for example "paragraph"
	Content []TextNode `json:"content,omitempty"` // text runs inside the paragraph
}

// TextNode is a text run inside a paragraph.
type TextNode struct {
	Type string `json:"type"` // always "text"
	Text string `json:"text"` // the visible text
}

func FormatJiraUrl(url string, ticket string) string {
	if stringUtils.IsBlank(ticket) {
		return constants.EMPTY
	} else {
		return fmt.Sprintf(url, ticket)
	}
}

// JiraRequest is one worklog to push. Entries that were split at midnight are
// merged back into a single request per entry.
type JiraRequest struct {
	EntryUid  int64
	Ticket    string
	Started   time.Time
	Seconds   int64
	Note      string
	Skip      bool
	Payload   []byte
	EntryTime string
}

// JIRATimeLayout is the layout Jira expects: three-digit milliseconds and an
// offset without a colon.
const JIRATimeLayout = "2006-01-02T15:04:05.000-0700"

// UTCToJira converts an RFC3339 UTC timestamp, for example
// "2026-11-04T16:00:28+00:00", to the layout Jira expects.
func UTCToJira(utcStr string) (string, error) {
	t, err := time.Parse(time.RFC3339, utcStr)
	if err != nil {
		return "", fmt.Errorf("cannot parse %q as RFC3339 UTC timestamp: %w", utcStr, err)
	}

	return t.UTC().Format(JIRATimeLayout), nil
}

// NewPayload builds the JSON worklog body.
func NewPayload(started time.Time, seconds int64, note string) ([]byte, error) {
	var paragraph Block = Block{Type: "paragraph"}
	if len(note) > 0 {
		paragraph.Content = []TextNode{{Type: "text", Text: note}}
	}

	p := Payload{
		Started:          started.UTC().Format(JIRATimeLayout),
		TimeSpentSeconds: seconds,
		Comment: Comment{
			Type:    "doc",
			Version: 1,
			Content: []Block{paragraph},
		},
	}

	return json.Marshal(p)
}

// JiraNewRequests builds one request for each entry that has a ticket and has
// not been pushed. An entry records when the work ended, so the worklog starts
// at the entry time minus its duration. Requests whose rounded duration is
// below the Jira minimum are flagged with Skip.
func JiraNewRequests(roundToMinutes int64, entries []models.Entry) (result []JiraRequest, err error) {
	var requests []JiraRequest
	var index = map[int64]int{}

	for _, entry := range entries {
		var ticket string = entry.GetTicketAsString()
		var pushed string = entry.GetPushedAsString()

		if stringUtils.IsBlank(ticket) || !stringUtils.IsBlank(pushed) {
			continue
		}

		end, parseErr := time.Parse(time.RFC3339, entry.EntryDatetime)
		if parseErr != nil {
			return nil, fmt.Errorf("cannot parse %q as RFC3339 timestamp: %w", entry.EntryDatetime, parseErr)
		}
		var started time.Time = end.Add(-time.Duration(entry.Duration) * time.Second)

		if i, found := index[entry.Uid]; found {
			requests[i].Seconds += entry.Duration
			if started.Before(requests[i].Started) {
				requests[i].Started = started
			}
			continue
		}

		index[entry.Uid] = len(requests)
		requests = append(requests, JiraRequest{
			EntryUid:  entry.Uid,
			Ticket:    ticket,
			Started:   started,
			Seconds:   entry.Duration,
			Note:      entry.Note,
			EntryTime: entry.EntryDatetime,
		})
	}

	for i := range requests {
		requests[i].Seconds = util.Round(roundToMinutes, requests[i].Seconds)
		if requests[i].Seconds < constants.JIRA_MINIMUM_WORKLOG_SECONDS {
			requests[i].Skip = true
			continue
		}

		requests[i].Payload, err = NewPayload(requests[i].Started, requests[i].Seconds, requests[i].Note)
		if err != nil {
			return nil, err
		}
	}

	return requests, nil
}

// FormatWorklogReference stores the ticket and worklog id together so a later
// change can find the worklog even if the entry's ticket was amended.
func FormatWorklogReference(ticket string, worklogId string) string {
	return ticket + "/" + worklogId
}

// ParseWorklogReference splits a value written by FormatWorklogReference.
func ParseWorklogReference(value string) (ticket string, worklogId string, ok bool) {
	i := strings.LastIndex(value, "/")
	if i <= 0 || i == len(value)-1 {
		return constants.EMPTY, constants.EMPTY, false
	}

	return value[:i], value[i+1:], true
}

// Client sends worklog requests to Jira.
type Client struct {
	Credentials models.Credentials
}

// AddWorklog creates a worklog on the ticket and returns its id.
func (c Client) AddWorklog(ticket string, payload []byte) (string, error) {
	body, err := c.send(http.MethodPost, FormatJiraUrl(JiraLogWorkToTicketUrl, ticket), payload, http.StatusCreated)
	if err != nil {
		return constants.EMPTY, err
	}

	var created struct {
		Id string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Id == constants.EMPTY {
		return constants.EMPTY, nil
	}

	return created.Id, nil
}

// UpdateWorklog replaces an existing worklog on the ticket.
func (c Client) UpdateWorklog(ticket string, worklogId string, payload []byte) error {
	_, err := c.send(http.MethodPut, fmt.Sprintf(JiraWorklogUrl, ticket, worklogId), payload, http.StatusOK)
	return err
}

// DeleteWorklog removes an existing worklog from the ticket.
func (c Client) DeleteWorklog(ticket string, worklogId string) error {
	_, err := c.send(http.MethodDelete, fmt.Sprintf(JiraWorklogUrl, ticket, worklogId), nil, http.StatusNoContent)
	return err
}

func (c Client) send(method string, url string, payload []byte, expectedStatus int) ([]byte, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}

	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		return nil, err
	}

	request.Header.Add("Authorization", "Basic "+rest.BasicAuth(&c.Credentials))
	request.Header.Add("Accept", "application/json")
	if payload != nil {
		request.Header.Add("Content-Type", "application/json")
	}

	response, err := rest.HTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}

	if response.StatusCode != expectedStatus {
		var text string = strings.TrimSpace(string(body))
		if len(text) > 300 {
			text = text[:300] + "..."
		}
		return body, fmt.Errorf("%s %s", response.Status, text)
	}

	return body, nil
}
