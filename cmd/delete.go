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
	"khronos/internal/models"
	"log"
	"os"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// deleteCmd represents the delete command.
var deleteCmd = &cobra.Command{
	Use:   "delete",
	Short: constants.DELETE_SHORT_DESCRIPTION,
	Long:  constants.DELETE_LONG_DESCRIPTION,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		runDelete(cmd, args)
	},
}

func init() {
	deleteCmd.Flags().Bool(constants.FLAG_TODAY, false, "Pick the entry to delete from today's entries.")
	deleteCmd.Flags().String(constants.FLAG_DATE, constants.EMPTY, "Pick the entry to delete from the given day's entries, in "+constants.DATE_FORMAT_YYYY_MM_DD+" format or natural language.")
	deleteCmd.MarkFlagsMutuallyExclusive(constants.FLAG_TODAY, constants.FLAG_DATE)
	rootCmd.AddCommand(deleteCmd)
}

func runDelete(cmd *cobra.Command, _ []string) {
	today, _ := cmd.Flags().GetBool(constants.FLAG_TODAY)
	date, _ := cmd.Flags().GetString(constants.FLAG_DATE)

	db := database.New(viper.GetString(constants.DATABASE_FILE))

	var entry models.Entry
	if today || !stringUtils.IsEmpty(date) {
		var entries []models.Entry
		if today {
			entries = db.GetEntriesBetween(localDayRange(localNow()))
		} else {
			entries = db.GetEntriesBetween(localDayRange(mustParseDate(constants.FLAG_DATE, date)))
		}

		if len(entries) == 0 {
			log.Printf("%s\n", color.YellowString("No entries found."))
			return
		}

		idx, ok, err := selectEntry("Select an entry to delete", entries)
		if err != nil {
			log.Fatalf("%s: Error running entry selector. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		if !ok {
			log.Printf("%s\n", color.YellowString("Nothing deleted."))
			return
		}

		entry = entries[idx]
	} else {
		entry = db.GetLastEntry()
		if entry.Uid == constants.UNKNOWN_UID {
			log.Printf("%s\n", color.YellowString("There are no entries to delete."))
			return
		}
	}

	log.Printf("You are about to delete this entry\n%s\n\n", entry.Dump(true, constants.INDENT_AMOUNT))
	if !yesNoPrompt("Delete it?") {
		log.Printf("%s\n", color.YellowString("Nothing deleted."))
		return
	}

	deletePushedWorklog(entry)

	// The next entry absorbs the deleted time, so it is looked up first.
	next, hasNext := db.GetNextEntryUid(entry.EntryDatetime)

	db.DeleteEntry(entry.Uid)
	log.Printf("%s\n", color.GreenString("Entry deleted."))

	if hasNext {
		reviewPushedChanges(db, []int64{next})
	}
}
