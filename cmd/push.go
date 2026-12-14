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
	"khronos/internal/jira"
	"khronos/internal/models"
	"khronos/internal/rest"
	"khronos/internal/util"
	"log"
	"os"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// pushCmd represents the push command.
var pushCmd = &cobra.Command{
	Use:   "push",
	Short: constants.PUSH_SHORT_DESCRIPTION,
	Long:  constants.PUSH_LONG_DESCRIPTION,
	Run: func(cmd *cobra.Command, args []string) {
		runPush(cmd, args)
	},
}

func init() {
	pushCmd.Flags().Bool(constants.FLAG_DRY_RUN, false, "Show what would be pushed without contacting Jira.")
	pushCmd.Flags().Bool(constants.FLAG_NO_ROUNDING, false, "Push unrounded durations.")
	rootCmd.AddCommand(pushCmd)
}

func runPush(cmd *cobra.Command, _ []string) {
	dryRun, _ := cmd.Flags().GetBool(constants.FLAG_DRY_RUN)
	noRounding, _ := cmd.Flags().GetBool(constants.FLAG_NO_ROUNDING)

	roundToMinutes = viper.GetInt64(constants.ROUND_TO_MINUTES)
	if noRounding {
		roundToMinutes = 0
	}

	if !dryRun {
		pushCredentials = validatePush()
	}

	db := database.New(viper.GetString(constants.DATABASE_FILE))
	var unpushed []models.Entry = db.GetUnpushedEntries()
	if len(unpushed) == 0 {
		log.Printf("%s\n", color.GreenString("There are no unpushed entries."))
		return
	}

	// Durations depend on the entry before each unpushed entry, so every entry
	// from the first unpushed day onward is loaded and then narrowed down.
	var uids = map[int64]bool{}
	for _, entry := range unpushed {
		uids[entry.Uid] = true
	}

	start, _ := localDayRange(*carbon.Parse(unpushed[0].EntryDatetime))
	_, end := localDayRange(localNow())

	var entries []models.Entry
	for _, entry := range loadEntries(db, start, end) {
		if uids[entry.Uid] {
			entries = append(entries, entry)
		}
	}

	pushEntries(db, entries, dryRun)
}

func validatePush() models.Credentials {
	if stringUtils.IsBlank(viper.GetString(constants.PUSH_URL)) {
		log.Fatalf("%s: Missing push url.  Please correct your configuration.\n", color.RedString(constants.FATAL_NORMAL_CASE))
		os.Exit(1)
	}

	return rest.ReadCredentials()
}

// pushConfigured reports whether enough push configuration exists to talk to
// Jira, without exiting when it does not.
func pushConfigured() bool {
	return !stringUtils.IsBlank(viper.GetString(constants.PUSH_URL)) &&
		!stringUtils.IsBlank(viper.GetString(constants.PUSH_USERNAME)) &&
		!stringUtils.IsBlank(viper.GetString(constants.PUSH_API_KEY))
}

type pushResult struct {
	request jira.JiraRequest
	result  string
	failed  bool
	detail  string
}

// pushEntries pushes every unpushed entry with a ticket. A failure does not
// stop the remaining entries, and a summary is printed at the end. Entries
// below the Jira minimum are marked as skipped rather than pushed.
func pushEntries(db *database.Database, entries []models.Entry, dryRun bool) {
	requests, err := jira.JiraNewRequests(roundToMinutes, entries)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	if len(requests) == 0 {
		log.Printf("\n%s\n", color.GreenString("There are no unpushed entries."))
		return
	}

	if viper.GetBool(constants.DEBUG) {
		log.Printf("\n*****\nDumping all Jira requests...\n*****\n")
		for _, request := range requests {
			log.Printf("Entry UID: %d Ticket: %s Payload: %s\n", request.EntryUid, request.Ticket, string(request.Payload))
		}
	}

	if dryRun {
		var results []pushResult
		for _, request := range requests {
			var result string = "Would push"
			if request.Skip {
				result = "Would skip (under 1 minute)"
			}
			results = append(results, pushResult{request: request, result: result})
		}

		log.Printf("\n")
		printPushSummary(results)
		log.Printf("\n%s\n", color.YellowString("Dry run: nothing was pushed."))
		return
	}

	log.Printf("\n")
	printPushSummary(pendingResults(requests))

	yesNo := yesNoPrompt("\nThere are %d unpushed entries. Push them to the server?", len(requests))
	if !yesNo {
		log.Printf("%s\n", color.YellowString("Entries NOT pushed."))
		return
	}

	var client jira.Client = jira.Client{Credentials: pushCredentials}
	var results []pushResult
	var failures int

	_ = util.RunWithSpinner("Pushing entries", func() error {
		for _, request := range requests {
			if request.Skip {
				db.SetEntryProperty(request.EntryUid, constants.PUSHED, constants.PUSHED_SKIPPED)
				results = append(results, pushResult{request: request, result: "Skipped (under 1 minute)"})
				continue
			}

			worklogId, err := client.AddWorklog(request.Ticket, request.Payload)
			if err != nil {
				failures++
				results = append(results, pushResult{request: request, result: "Failed", failed: true, detail: err.Error()})
				continue
			}

			db.UpdateEntryPushed(request.EntryUid)
			if worklogId != constants.EMPTY {
				db.SetEntryProperty(request.EntryUid, constants.WORKLOG, jira.FormatWorklogReference(request.Ticket, worklogId))
			}
			results = append(results, pushResult{request: request, result: "Pushed"})
		}

		if failures > 0 {
			return fmt.Errorf("%d failed", failures)
		}
		return nil
	})

	log.Printf("\n")
	printPushSummary(results)

	if failures > 0 {
		log.Printf("\n")
		for _, r := range results {
			if r.failed {
				log.Printf("%s %s: %s\n", color.RedString(r.request.Ticket),
					carbon.CreateFromStdTime(r.request.Started, carbon.Local).ToDateTimeString(), r.detail)
			}
		}

		log.Printf("\n%s: %d of %d entries failed. Check the ticket, and your Jira url, username, and/or api_key, then run push again.\n",
			color.RedString(constants.FATAL_NORMAL_CASE), failures, len(requests))
		os.Exit(1)
	}

	log.Printf("%s\n", color.GreenString("Entries pushed."))
}

func pendingResults(requests []jira.JiraRequest) []pushResult {
	var results []pushResult
	for _, request := range requests {
		var result string = "Push"
		if request.Skip {
			result = "Skip (under 1 minute)"
		}
		results = append(results, pushResult{request: request, result: result})
	}
	return results
}

func printPushSummary(results []pushResult) {
	var t table.Writer = table.NewWriter()
	SetReportTableStyle(t)
	t.AppendHeader(table.Row{constants.DATE_NORMAL_CASE, constants.TICKET_NORMAL_CASE, constants.DURATION_NORMAL_CASE,
		constants.NOTE_NORMAL_CASE, constants.RESULT_NORMAL_CASE})

	for _, r := range results {
		var result string = r.result
		if r.failed {
			result = color.RedString(result)
		}

		t.AppendRow(table.Row{
			carbon.CreateFromStdTime(r.request.Started, carbon.Local).Format(constants.CARBON_DATE_FORMAT),
			r.request.Ticket,
			secondsToHuman(r.request.Seconds, true),
			r.request.Note,
			result,
		})
	}

	log.Println(t.Render())
}
