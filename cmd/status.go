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
	"strings"

	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// statusCmd represents the status command.
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: constants.STATUS_SHORT_DESCRIPTION,
	Long:  constants.STATUS_LONG_DESCRIPTION,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		runStatus(cmd, args)
	},
}

func init() {
	rootCmd.AddCommand(statusCmd)
}

func runStatus(_ *cobra.Command, _ []string) {
	roundToMinutes = viper.GetInt64(constants.ROUND_TO_MINUTES)

	db := database.New(viper.GetString(constants.DATABASE_FILE))
	var now carbon.Carbon = localNow()

	var last models.Entry = db.GetLastEntry()
	if last.Uid == constants.UNKNOWN_UID {
		log.Printf("%s\n", color.YellowString("There are no entries yet. Run '"+constants.APPLICATION_NAME_LOWERCASE+" hello' to start tracking time."))
		return
	}

	var lastTime carbon.Carbon = *carbon.Parse(last.EntryDatetime).SetTimezone(carbon.Local)

	log.Printf("%s%s\n", color.YellowString("Last entry:"), last.Dump(false, 1))

	if _, started := db.GetHelloForDay(now); !started {
		log.Printf("%s\n", color.YellowString("Time tracking has not been started today. Run '"+constants.APPLICATION_NAME_LOWERCASE+" hello' to start."))
	} else if lastTime.IsSameDay(&now) {
		var since int64 = now.DiffAbsInSeconds(&lastTime)
		var label string = "Since last entry"
		if strings.EqualFold(last.Project, constants.BREAK) {
			label = "Since break ended"
		}
		log.Printf("%s: %s\n", label, color.CyanString(secondsToHuman(since, true)+" not logged yet"))
	}

	dayStart, dayEnd := localDayRange(now)
	todayWork, todayBreak := workAndBreakSeconds(loadEntries(db, dayStart, dayEnd))
	if todayBreak > 0 {
		log.Printf("Today: %s worked, %s on break\n", secondsToHuman(todayWork, true), secondsToHuman(todayBreak, true))
	} else {
		log.Printf("Today: %s worked\n", secondsToHuman(todayWork, true))
	}

	weekStart, weekEnd := currentWeekRange(now)
	weekWork, _ := workAndBreakSeconds(loadEntries(db, weekStart, weekEnd))
	log.Printf("This week: %s worked\n", secondsToHuman(weekWork, true))

	if line := targetProgress("Daily Target", todayWork, viper.GetFloat64(constants.TARGET_HOURS_PER_DAY)); line != constants.EMPTY {
		log.Println(line)
	}

	if line := targetProgress("Weekly Target", weekWork, viper.GetFloat64(constants.TARGET_HOURS_PER_WEEK)); line != constants.EMPTY {
		log.Println(line)
	}
}
