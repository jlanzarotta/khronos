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
	"fmt"
	"khronos/constants"
	"khronos/internal/database"
	"khronos/internal/models"
	"khronos/internal/util"
	"log"
	"os"
	"strings"
	"time"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/ijt/go-anytime"
	"github.com/spf13/viper"
)

// localNow returns the current time in the local timezone. Report ranges are
// built from local days and converted to UTC only when the database is queried.
func localNow() carbon.Carbon {
	return *carbon.Now(carbon.Local)
}

// localDayRange returns the start and end of the local calendar day that
// contains c.
func localDayRange(c carbon.Carbon) (carbon.Carbon, carbon.Carbon) {
	var local *carbon.Carbon = c.Copy().SetTimezone(carbon.Local)
	return *local.Copy().StartOfDay(), *local.Copy().EndOfDay()
}

// parseDate accepts a YYYY-MM-DD date or a natural language date such as
// "last monday" and returns it as a local time.
func parseDate(value string) (carbon.Carbon, error) {
	value = strings.TrimSpace(value)

	if t, err := time.ParseInLocation(constants.DATE_FORMAT, value, time.Local); err == nil {
		return *carbon.CreateFromStdTime(t, carbon.Local), nil
	}

	t, err := anytime.Parse(value, time.Now())
	if err != nil {
		return carbon.Carbon{}, fmt.Errorf("unable to parse date %q, use %s or a natural language date such as \"last monday\"",
			value, constants.DATE_FORMAT_YYYY_MM_DD)
	}

	return *carbon.CreateFromStdTime(t.In(time.Local), carbon.Local), nil
}

// mustParseDate is parseDate for command line flags, where a bad value is fatal.
func mustParseDate(flag string, value string) carbon.Carbon {
	c, err := parseDate(value)
	if err != nil {
		log.Fatalf("%s: --%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), flag, err.Error())
		os.Exit(1)
	}

	return c
}

// loadEntries returns the entries between start and end with durations
// computed. Filtering must happen after this, because an entry's duration
// depends on the entry recorded before it.
func loadEntries(db *database.Database, start carbon.Carbon, end carbon.Carbon) []models.Entry {
	return computeDurations(db.GetEntriesBetween(start, end))
}

// computeDurations sets each entry's duration to the time since the entry
// before it, splits entries that cross midnight, and drops the hello entries.
// The first entry of a day, or a hello, is measured from midnight.
func computeDurations(entries []models.Entry) []models.Entry {
	var newEntries []models.Entry

	if viper.GetBool(constants.DEBUG) {
		log.Printf("\n*****\nUpdating entries with durations...\n*****\n")
	}

	for index := range entries {
		var current carbon.Carbon = *carbon.Parse(entries[index].EntryDatetime).SetTimezone(carbon.Local)
		if current.Error != nil {
			log.Fatalf("%s: Unable to parse EntryDateTime. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), current.Error)
			os.Exit(1)
		}

		if index == 0 || strings.EqualFold(entries[index].Project, constants.HELLO) {
			var midnight carbon.Carbon = *current.Copy().StartOfDay()
			var entry models.Entry = copyEntry(entries[index])
			entry.Duration = current.DiffAbsInSeconds(&midnight)
			newEntries = append(newEntries, entry)
			continue
		}

		var prior carbon.Carbon = *carbon.Parse(entries[index-1].EntryDatetime).SetTimezone(carbon.Local)
		if prior.Error != nil {
			log.Fatalf("%s: Unable to parse EntryDateTime. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), prior.Error)
			os.Exit(1)
		}

		if !current.IsSameDay(&prior) {
			// The entry crossed midnight, so it is split into the part before
			// midnight and the part after.
			if viper.GetBool(constants.DEBUG) {
				log.Printf("We went over midnight.\n")
				log.Printf("    current[%s] prior[%s]\n", &current, &prior)
				log.Printf("    prior midnight[%s]\n", prior.Copy().EndOfDay())
			}

			var before models.Entry = copyEntry(entries[index])
			before.EntryDatetime = prior.Copy().EndOfDay().ToRfc3339String(carbon.UTC)
			before.Duration = prior.Copy().EndOfDay().DiffAbsInSeconds(&prior)
			newEntries = append(newEntries, before)

			var after models.Entry = copyEntry(entries[index])
			after.Duration = current.Copy().StartOfDay().DiffAbsInSeconds(&current)
			newEntries = append(newEntries, after)
			continue
		}

		var entry models.Entry = copyEntry(entries[index])
		entry.Duration = current.DiffAbsInSeconds(&prior)
		newEntries = append(newEntries, entry)
	}

	if viper.GetBool(constants.DEBUG) {
		log.Printf("\n*****\nDumping the NEW Entries collection...\n*****\n")
		for index, entry := range newEntries {
			log.Printf("Index[%d] UID[%d], Project[%s], Note[%#v], EntryDatetime[%s], Properties[%#v] Duration[%d or %s]\n",
				index, entry.Uid, entry.Project, entry.Note, entry.EntryDatetime, entry.GetPropertiesAsString(), entry.Duration,
				secondsToHuman(entry.Duration, true))
		}
	}

	var withoutHello []models.Entry
	for _, entry := range newEntries {
		if !strings.EqualFold(entry.Project, constants.HELLO) {
			withoutHello = append(withoutHello, entry)
		}
	}

	return withoutHello
}

func copyEntry(source models.Entry) models.Entry {
	var entry models.Entry = models.NewEntry(source.Uid, source.Project, source.Note, source.EntryDatetime)
	entry.Properties = source.Properties
	entry.Duration = source.Duration
	return entry
}

// filterEntries keeps the entries that match every non-empty filter, ignoring
// case.
func filterEntries(entries []models.Entry, project string, task string, ticket string) []models.Entry {
	if stringUtils.IsBlank(project) && stringUtils.IsBlank(task) && stringUtils.IsBlank(ticket) {
		return entries
	}

	var result []models.Entry
	for _, entry := range entries {
		if !stringUtils.IsBlank(project) && !strings.EqualFold(entry.Project, project) {
			continue
		}

		if !stringUtils.IsBlank(task) && !entry.HasTask(task) {
			continue
		}

		if !stringUtils.IsBlank(ticket) && !strings.EqualFold(entry.GetTicketAsString(), ticket) {
			continue
		}

		result = append(result, entry)
	}

	return result
}

// workAndBreakSeconds totals the rounded durations of the entries, keeping
// breaks separate.
func workAndBreakSeconds(entries []models.Entry) (work int64, onBreak int64) {
	for _, entry := range entries {
		if strings.EqualFold(entry.Project, constants.BREAK) {
			onBreak += util.Round(roundToMinutes, entry.Duration)
		} else {
			work += util.Round(roundToMinutes, entry.Duration)
		}
	}

	return work, onBreak
}

// targetProgress describes the worked time against a target in hours, or
// returns an empty string when no target is configured.
func targetProgress(label string, workSeconds int64, targetHours float64) string {
	if targetHours <= 0 {
		return constants.EMPTY
	}

	var target int64 = int64(targetHours * float64(secondsPerHour))
	var detail string
	if workSeconds < target {
		detail = color.YellowString(secondsToHuman(target-workSeconds, true) + " remaining")
	} else if workSeconds > target {
		detail = color.GreenString(secondsToHuman(workSeconds-target, true) + " over")
	} else {
		detail = color.GreenString("target met")
	}

	var worked string = secondsToHuman(workSeconds, true)
	if workSeconds == 0 {
		worked = "nothing yet"
	}

	return fmt.Sprintf("%s: %s of %s (%s)", label, worked, secondsToHuman(target, true), detail)
}

// currentWeekRange returns the local start and end of the week containing c,
// honoring the week_start setting.
func currentWeekRange(c carbon.Carbon) (carbon.Carbon, carbon.Carbon) {
	var start carbon.Carbon = *c.Copy().SetTimezone(carbon.Local)
	var end carbon.Carbon = *start.Copy()
	dateRange(&start, &end)
	return start, end
}

// roundSeconds rounds a duration using the current rounding setting.
func roundSeconds(seconds int64) int64 {
	return util.Round(roundToMinutes, seconds)
}
