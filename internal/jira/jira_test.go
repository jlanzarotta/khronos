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
	"encoding/json"
	"khronos/constants"
	"khronos/internal/models"
	"testing"
)

func ticketEntry(uid int64, datetime string, seconds int64) models.Entry {
	var e models.Entry = models.NewEntry(uid, "proj", "did things", datetime)
	e.AddEntryProperty(constants.TICKET, "ABC-1")
	e.AddEntryProperty(constants.PUSHED, constants.EMPTY)
	e.Duration = seconds
	return e
}

func TestJiraNewRequests(t *testing.T) {
	var entries = []models.Entry{
		ticketEntry(1, "2026-12-14T10:00:00+00:00", 3600),
		ticketEntry(2, "2026-12-14T10:05:00+00:00", 300),
		ticketEntry(3, "2026-12-14T23:59:59+00:00", 1800),
		ticketEntry(3, "2026-12-15T00:30:00+00:00", 1800),
	}

	requests, err := JiraNewRequests(15, entries)
	if err != nil {
		t.Fatal(err)
	}

	if len(requests) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(requests))
	}

	var payload Payload
	if err := json.Unmarshal(requests[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Started != "2026-12-14T09:00:00.000+0000" || payload.TimeSpentSeconds != 3600 {
		t.Errorf("unexpected first payload %+v", payload)
	}

	if !requests[1].Skip || requests[1].Payload != nil {
		t.Errorf("expected the 5 minute entry to be skipped, got %+v", requests[1])
	}

	if requests[2].Seconds != 3600 || requests[2].Started.Format("15:04:05") != "23:29:59" {
		t.Errorf("expected the split entry to be merged, got %+v", requests[2])
	}
}

func TestNewPayloadWithoutNote(t *testing.T) {
	var e models.Entry = ticketEntry(1, "2026-12-14T10:00:00+00:00", 3600)
	e.Note = constants.EMPTY

	requests, err := JiraNewRequests(0, []models.Entry{e})
	if err != nil {
		t.Fatal(err)
	}

	var payload map[string]any
	if err := json.Unmarshal(requests[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}

	var block = payload["comment"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if _, found := block["content"]; found {
		t.Errorf("an empty note must not produce an empty text node: %v", block)
	}
}

func TestWorklogReference(t *testing.T) {
	ticket, id, ok := ParseWorklogReference(FormatWorklogReference("ABC-12", "10010"))
	if !ok || ticket != "ABC-12" || id != "10010" {
		t.Errorf("round trip failed: %s %s %v", ticket, id, ok)
	}

	if _, _, ok := ParseWorklogReference("garbage"); ok {
		t.Errorf("garbage parsed")
	}
}
