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
	"khronos/internal/database"
	"khronos/internal/jira"
	"khronos/internal/models"
	"khronos/internal/rest"
	"log"
	"strings"
	"time"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/spf13/viper"
)

// isPushed reports whether the entry has a worklog in Jira.
func isPushed(entry models.Entry) bool {
	var pushed string = entry.GetPushedAsString()
	return !stringUtils.IsBlank(pushed) && !strings.EqualFold(pushed, constants.PUSHED_SKIPPED)
}

// affectedUids returns the entry's uid plus the uid of the entry recorded right
// after it, whose duration also changes when this entry moves or disappears.
func affectedUids(db *database.Database, entry models.Entry) []int64 {
	var uids []int64 = []int64{entry.Uid}
	if next, found := db.GetNextEntryUid(entry.EntryDatetime); found {
		uids = append(uids, next)
	}
	return uids
}

// reviewPushedChanges looks at entries whose duration or details just changed
// and, for any that were already pushed, offers to bring their Jira worklogs
// back in line. Worklogs recorded before worklog ids were stored can only be
// reported, not fixed.
func reviewPushedChanges(db *database.Database, uids []int64) {
	var stale []models.Entry
	var seen = map[int64]bool{}

	for _, uid := range uids {
		if seen[uid] || uid == constants.UNKNOWN_UID {
			continue
		}
		seen[uid] = true

		var entry models.Entry = db.GetEntry(uid)
		if entry.Uid != uid {
			continue
		}

		// An entry skipped for being under a minute may be long enough now.
		if strings.EqualFold(entry.GetPushedAsString(), constants.PUSHED_SKIPPED) {
			db.SetEntryProperty(uid, constants.PUSHED, constants.EMPTY)
			log.Printf("Entry %d was skipped by an earlier push and will be checked again by the next push.\n", uid)
			continue
		}

		if isPushed(entry) {
			stale = append(stale, entry)
		}
	}

	if len(stale) == 0 {
		return
	}

	log.Printf("\n%s\n", color.YellowString(constants.AFFECTED_WORKLOGS_HEADER))
	for _, entry := range stale {
		log.Printf("%s\n", entry.Dump(false, constants.INDENT_AMOUNT))
	}

	var fixable []models.Entry
	for _, entry := range stale {
		if _, _, ok := jira.ParseWorklogReference(entry.GetPropertyValue(constants.WORKLOG)); ok {
			fixable = append(fixable, entry)
		} else {
			log.Printf("%s\n", color.YellowString("Entry %d was pushed before worklog ids were recorded. Update its worklog on %s in Jira by hand.",
				entry.Uid, entry.GetTicketAsString()))
		}
	}

	if len(fixable) == 0 {
		return
	}

	if !pushConfigured() {
		log.Printf("%s\n", color.YellowString("Push is not configured, so update these worklogs in Jira by hand."))
		return
	}

	if !yesNoPrompt("\nUpdate %d worklog(s) in Jira to match?", len(fixable)) {
		log.Printf("%s\n", color.YellowString("Jira worklogs NOT updated."))
		return
	}

	roundToMinutes = viper.GetInt64(constants.ROUND_TO_MINUTES)
	var client jira.Client = jira.Client{Credentials: rest.ReadCredentials()}

	for _, entry := range fixable {
		syncWorklog(db, client, entry)
	}
}

// syncWorklog updates, moves or removes the entry's worklog so that it matches
// the entry as it is now.
func syncWorklog(db *database.Database, client jira.Client, entry models.Entry) {
	worklogTicket, worklogId, _ := jira.ParseWorklogReference(entry.GetPropertyValue(constants.WORKLOG))
	var ticket string = entry.GetTicketAsString()

	// A worklog cannot move between tickets, so the old one is removed and the
	// entry is queued to be pushed again.
	if !strings.EqualFold(ticket, worklogTicket) {
		if err := client.DeleteWorklog(worklogTicket, worklogId); err != nil {
			log.Printf("%s: Unable to delete worklog %s on %s. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), worklogId, worklogTicket, err.Error())
			return
		}

		db.RemoveEntryProperty(entry.Uid, constants.WORKLOG)
		db.SetEntryProperty(entry.Uid, constants.PUSHED, constants.EMPTY)
		log.Printf("Removed worklog %s from %s. Entry %d will be pushed to %s by the next push.\n", worklogId, worklogTicket, entry.Uid, ticket)
		return
	}

	started, seconds, ok := entryWorklogTime(db, entry)
	if !ok {
		log.Printf("%s: Unable to work out the duration of entry %d.\n", color.RedString(constants.FATAL_NORMAL_CASE), entry.Uid)
		return
	}

	if seconds < constants.JIRA_MINIMUM_WORKLOG_SECONDS {
		if err := client.DeleteWorklog(worklogTicket, worklogId); err != nil {
			log.Printf("%s: Unable to delete worklog %s on %s. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), worklogId, worklogTicket, err.Error())
			return
		}

		db.RemoveEntryProperty(entry.Uid, constants.WORKLOG)
		db.SetEntryProperty(entry.Uid, constants.PUSHED, constants.PUSHED_SKIPPED)
		log.Printf("Removed worklog %s from %s because entry %d is now under 1 minute.\n", worklogId, worklogTicket, entry.Uid)
		return
	}

	payload, err := jira.NewPayload(started, seconds, entry.Note)
	if err == nil {
		err = client.UpdateWorklog(worklogTicket, worklogId, payload)
	}
	if err != nil {
		log.Printf("%s: Unable to update worklog %s on %s. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), worklogId, worklogTicket, err.Error())
		return
	}

	db.UpdateEntryPushed(entry.Uid)
	log.Printf("Updated worklog %s on %s to %s.\n", worklogId, worklogTicket, secondsToHuman(seconds, true))
}

// deletePushedWorklog offers to remove the Jira worklog of an entry that is
// about to be deleted.
func deletePushedWorklog(entry models.Entry) {
	if !isPushed(entry) {
		return
	}

	worklogTicket, worklogId, ok := jira.ParseWorklogReference(entry.GetPropertyValue(constants.WORKLOG))
	if !ok || !pushConfigured() {
		log.Printf("%s\n", color.YellowString("This entry was pushed to %s. Remove its worklog in Jira by hand.", entry.GetTicketAsString()))
		return
	}

	if !yesNoPrompt("This entry was pushed to %s. Delete its worklog from Jira too?", worklogTicket) {
		return
	}

	var client jira.Client = jira.Client{Credentials: rest.ReadCredentials()}
	if err := client.DeleteWorklog(worklogTicket, worklogId); err != nil {
		log.Printf("%s: Unable to delete worklog %s on %s. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), worklogId, worklogTicket, err.Error())
		return
	}

	log.Printf("Removed worklog %s from %s.\n", worklogId, worklogTicket)
}

// entryWorklogTime recomputes when the entry's work started and its rounded
// duration, joining the two parts of an entry that crossed midnight.
func entryWorklogTime(db *database.Database, entry models.Entry) (time.Time, int64, bool) {
	var end carbon.Carbon = *carbon.Parse(entry.EntryDatetime)
	start, _ := localDayRange(*end.Copy().SubDay())
	_, last := localDayRange(end)

	var started time.Time
	var seconds int64
	var found bool

	for _, e := range loadEntries(db, start, last) {
		if e.Uid != entry.Uid {
			continue
		}

		partEnd, err := time.Parse(time.RFC3339, e.EntryDatetime)
		if err != nil {
			return time.Time{}, 0, false
		}

		var partStart time.Time = partEnd.Add(-time.Duration(e.Duration) * time.Second)
		if !found || partStart.Before(started) {
			started = partStart
		}
		seconds += e.Duration
		found = true
	}

	return started, roundSeconds(seconds), found
}
