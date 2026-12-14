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
	"log"
	"sort"
	"strings"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// checkCmd represents the check command.
var checkCmd = &cobra.Command{
	Use:   "check",
	Short: constants.CHECK_SHORT_DESCRIPTION,
	Long:  constants.CHECK_LONG_DESCRIPTION,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		runCheck(cmd, args)
	},
}

func init() {
	checkCmd.Flags().String(constants.FLAG_FROM, constants.EMPTY, "Inclusive start date, default is 30 days ago.")
	checkCmd.Flags().String(constants.FLAG_TO, constants.EMPTY, "Inclusive end date, default is today.")
	checkCmd.Flags().Bool(constants.FLAG_FIX, false, "Delete orphaned property rows.")
	rootCmd.AddCommand(checkCmd)
}

type checkIssue struct {
	when  carbon.Carbon
	issue string
	entry string
}

func runCheck(cmd *cobra.Command, _ []string) {
	fromStr, _ := cmd.Flags().GetString(constants.FLAG_FROM)
	toStr, _ := cmd.Flags().GetString(constants.FLAG_TO)
	fix, _ := cmd.Flags().GetBool(constants.FLAG_FIX)

	if viper.GetBool(constants.DISPLAY_TIME_IN_24H_FORMAT) {
		startEndTimeFormat = constants.CARBON_START_END_TIME_24H_FORMAT
	}

	var now carbon.Carbon = localNow()
	start, _ := localDayRange(*now.Copy().SubDays(30))
	_, end := localDayRange(now)
	if !stringUtils.IsEmpty(fromStr) {
		start, _ = localDayRange(mustParseDate(constants.FLAG_FROM, fromStr))
	}
	if !stringUtils.IsEmpty(toStr) {
		_, end = localDayRange(mustParseDate(constants.FLAG_TO, toStr))
	}

	// Entries in the future are included so they can be reported.
	db := database.New(viper.GetString(constants.DATABASE_FILE))
	var raw []models.Entry = db.GetEntriesBetween(start, *end.Copy().AddYears(100))

	log.Printf("%s\n", separator(fmt.Sprintf("Checking %s to %s", start.ToDateString(), end.ToDateString())))

	dayIssues, noHello := checkDays(raw, end, now)

	var issues []checkIssue
	issues = append(issues, dayIssues...)
	issues = append(issues, checkLongEntries(db, start, end, noHello)...)

	sort.SliceStable(issues, func(i, j int) bool { return issues[i].when.Lt(&issues[j].when) })

	if len(issues) == 0 {
		log.Printf("\n%s\n", color.GreenString("No entry problems found."))
	} else {
		var t table.Writer = table.NewWriter()
		t.SetStyle(table.StyleDefault)
		t.Style().Format.Header = text.FormatUpper
		t.AppendHeader(table.Row{constants.DATE_NORMAL_CASE, constants.TIME_NORMAL_CASE, constants.ISSUE_NORMAL_CASE, constants.PROJECT_TASK})
		for _, i := range issues {
			t.AppendRow(table.Row{i.when.Format(constants.CARBON_DATE_FORMAT), i.when.Format(startEndTimeFormat), i.issue, i.entry})
		}
		log.Printf("\n")
		log.Println(t.Render())
		log.Printf("\n%d problem(s) found. Use 'amend --date' or 'delete --date' to fix them.\n", len(issues))
	}

	var orphans int64 = db.CountOrphanedProperties()
	if orphans > 0 {
		if fix {
			log.Printf("%s\n", color.GreenString("Deleted %d orphaned property row(s).", db.DeleteOrphanedProperties()))
		} else {
			log.Printf("%s\n", color.YellowString("Found %d orphaned property row(s). Run 'check --%s' to delete them.", orphans, constants.FLAG_FIX))
		}
	}
}

func describeEntry(entry models.Entry) string {
	if strings.EqualFold(entry.Project, constants.HELLO) {
		return constants.COMMAND_HELLO
	}

	if strings.EqualFold(entry.Project, constants.BREAK) {
		return "break"
	}

	var tasks string = entry.GetTasksAsString()
	if len(tasks) == 0 {
		return entry.Project
	}

	return entry.Project + constants.TASK_DELIMITER + strings.ReplaceAll(tasks, ", ", constants.TASK_DELIMITER)
}

// checkDays looks at each local day for missing or misplaced hellos, duplicate
// times and entries in the future. It also returns the uids of the entries on
// days without a hello.
func checkDays(entries []models.Entry, end carbon.Carbon, now carbon.Carbon) ([]checkIssue, map[int64]bool) {
	var issues []checkIssue
	var noHello = map[int64]bool{}
	var days = map[string][]models.Entry{}
	var order []string

	for _, entry := range entries {
		var when carbon.Carbon = *carbon.Parse(entry.EntryDatetime).SetTimezone(carbon.Local)

		if when.Gt(&now) {
			issues = append(issues, checkIssue{when, "Entry is in the future", describeEntry(entry)})
			continue
		}

		if when.Gt(&end) {
			continue
		}

		var key string = when.Format(constants.CARBON_DATE_FORMAT)
		if _, found := days[key]; !found {
			order = append(order, key)
		}
		days[key] = append(days[key], entry)
	}

	var today string = now.Format(constants.CARBON_DATE_FORMAT)

	for _, key := range order {
		var dayEntries []models.Entry = days[key]
		var helloIndex int = -1
		var hellos int = 0

		for i, entry := range dayEntries {
			if strings.EqualFold(entry.Project, constants.HELLO) {
				hellos++
				if helloIndex < 0 {
					helloIndex = i
				}
			}
		}

		var first carbon.Carbon = *carbon.Parse(dayEntries[0].EntryDatetime).SetTimezone(carbon.Local)

		if hellos == 0 {
			issues = append(issues, checkIssue{first, "No hello for this day", describeEntry(dayEntries[0])})
			for _, entry := range dayEntries {
				noHello[entry.Uid] = true
			}
		} else if hellos > 1 {
			issues = append(issues, checkIssue{first, fmt.Sprintf("%d hellos on the same day", hellos), constants.COMMAND_HELLO})
		}

		if hellos > 0 && len(dayEntries) == hellos && key != today {
			issues = append(issues, checkIssue{first, "Only a hello was recorded", constants.COMMAND_HELLO})
		}

		for i := 0; i < helloIndex; i++ {
			var when carbon.Carbon = *carbon.Parse(dayEntries[i].EntryDatetime).SetTimezone(carbon.Local)
			issues = append(issues, checkIssue{when, "Entry is before the day's hello", describeEntry(dayEntries[i])})
		}

		for i := 1; i < len(dayEntries); i++ {
			if dayEntries[i].EntryDatetime == dayEntries[i-1].EntryDatetime {
				var when carbon.Carbon = *carbon.Parse(dayEntries[i].EntryDatetime).SetTimezone(carbon.Local)
				issues = append(issues, checkIssue{when, "Same time as the entry before it", describeEntry(dayEntries[i])})
			}
		}
	}

	return issues, noHello
}

// checkLongEntries flags entries longer than check_long_entry_hours, which is
// usually a forgotten add. Days without a hello are skipped because their
// first entry is measured from the previous day and is already reported.
func checkLongEntries(db *database.Database, start carbon.Carbon, end carbon.Carbon, skip map[int64]bool) []checkIssue {
	var limitHours float64 = viper.GetFloat64(constants.CHECK_LONG_ENTRY_HOURS)
	if limitHours <= 0 {
		return nil
	}

	var limit int64 = int64(limitHours * float64(secondsPerHour))
	var issues []checkIssue

	for _, entry := range loadEntries(db, start, end) {
		if entry.Duration > limit && !skip[entry.Uid] {
			var when carbon.Carbon = *carbon.Parse(entry.EntryDatetime).SetTimezone(carbon.Local)
			issues = append(issues, checkIssue{when, "Entry lasted " + secondsToHuman(entry.Duration, true), describeEntry(entry)})
		}
	}

	return issues
}
