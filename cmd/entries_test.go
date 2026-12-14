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
package cmd

import (
	"khronos/constants"
	"khronos/internal/models"
	"testing"
)

func newTestEntry(uid int64, project string, datetime string, tasks ...string) models.Entry {
	var e models.Entry = models.NewEntry(uid, project, constants.EMPTY, datetime)
	for _, task := range tasks {
		e.AddEntryProperty(constants.TASK, task)
	}
	return e
}

func TestComputeDurationsThenFilter(t *testing.T) {
	var entries = []models.Entry{
		newTestEntry(1, constants.HELLO, "2026-12-14T08:00:00+00:00"),
		newTestEntry(2, "foo", "2026-12-14T09:00:00+00:00", "a"),
		newTestEntry(3, "bar", "2026-12-14T10:00:00+00:00", "b"),
		newTestEntry(4, "foo", "2026-12-14T11:00:00+00:00", "c"),
	}

	var result []models.Entry = filterEntries(computeDurations(entries), "FOO", constants.EMPTY, constants.EMPTY)
	if len(result) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(result))
	}

	for _, e := range result {
		if e.Duration != 3600 {
			t.Errorf("entry %d: expected 3600 seconds, got %d", e.Uid, e.Duration)
		}
	}

	if got := filterEntries(computeDurations(entries), constants.EMPTY, "c", constants.EMPTY); len(got) != 1 || got[0].Uid != 4 {
		t.Errorf("task filter returned %v", got)
	}
}

func TestResolveFavorite(t *testing.T) {
	var favs = []Favorite{
		{Favorite: "general+training", Alias: "train"},
		{Favorite: "general+product development"},
		{Favorite: "general+personal time"},
	}

	var cases = []struct {
		value string
		want  int
		ok    bool
	}{
		{"1", 0, true},
		{"3", 2, true},
		{"4", -1, false},
		{"train", 0, true},
		{"TRAIN", 0, true},
		{"general+personal time", 2, true},
		{"product", 1, true},
		{"general", -1, false},
		{"nothing", -1, false},
	}

	for _, c := range cases {
		got, err := resolveFavorite(c.value, favs)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("resolveFavorite(%q) = %d, %v; want %d, ok=%v", c.value, got, err, c.want, c.ok)
		}
	}
}

func TestParseDate(t *testing.T) {
	c, err := parseDate("2026-03-02")
	if err != nil || c.Format(constants.CARBON_DATE_FORMAT) != "2026-03-02" {
		t.Errorf("parseDate(2026-03-02) = %v, %v", c, err)
	}

	if _, err := parseDate("yesterday"); err != nil {
		t.Errorf("parseDate(yesterday) failed: %v", err)
	}

	if _, err := parseDate("not a date at all"); err == nil {
		t.Errorf("parseDate accepted garbage")
	}
}

func TestFilterCompletions(t *testing.T) {
	var got []string = filterCompletions([]string{"Alpha+x", "alpha+x", "beta", "train\tgeneral+training"}, "a")
	if len(got) != 1 || got[0] != "Alpha+x" {
		t.Errorf("filterCompletions = %v", got)
	}
}
