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
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// registerCompletions adds completions for project+task values, favorites,
// projects, tasks and tickets. It runs from Execute because flags must exist
// before a completion can be attached to them, and init order follows file
// names. Cobra already provides the 'completion' command for the shell script.
func registerCompletions() {
	addCmd.ValidArgsFunction = completeProjectTask

	_ = addCmd.RegisterFlagCompletionFunc(constants.FAVORITE, completeFavorites)
	_ = addCmd.RegisterFlagCompletionFunc(constants.FLAG_TICKET, completeTickets)
	_ = reportCmd.RegisterFlagCompletionFunc(constants.FLAG_PROJECT, completeProjects)
	_ = reportCmd.RegisterFlagCompletionFunc(constants.FLAG_TASK, completeTasks)
	_ = reportCmd.RegisterFlagCompletionFunc(constants.FLAG_TICKET, completeTickets)
}

// completionDatabase opens the database only when it already exists, so that
// completing never creates one.
func completionDatabase() (*database.Database, bool) {
	var filename string = viper.GetString(constants.DATABASE_FILE)
	if _, err := os.Stat(filename); err != nil {
		return nil, false
	}
	return database.New(filename), true
}

func completeProjectTask(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var candidates []string
	for _, f := range loadFavorites() {
		candidates = append(candidates, f.Favorite)
	}

	if db, ok := completionDatabase(); ok {
		candidates = append(candidates, db.GetDistinctProjectTasks()...)
		db.Close()
	}

	return filterCompletions(candidates, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeFavorites(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var candidates []string
	for _, f := range loadFavorites() {
		if len(f.Alias) > 0 {
			candidates = append(candidates, f.Alias+"\t"+f.Favorite)
		} else {
			candidates = append(candidates, f.Favorite)
		}
	}

	return filterCompletions(candidates, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeProjects(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var candidates []string
	if db, ok := completionDatabase(); ok {
		candidates = db.GetDistinctProjects()
		db.Close()
	}

	return filterCompletions(candidates, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeTasks(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var candidates []string
	if db, ok := completionDatabase(); ok {
		candidates = db.GetDistinctPropertyValues(constants.TASK)
		db.Close()
	}

	return filterCompletions(candidates, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func completeTickets(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var candidates []string
	for _, f := range loadFavorites() {
		if len(f.Ticket) > 0 {
			candidates = append(candidates, f.Ticket)
		}
	}

	if db, ok := completionDatabase(); ok {
		candidates = append(candidates, db.GetDistinctPropertyValues(constants.TICKET)...)
		db.Close()
	}

	return filterCompletions(candidates, toComplete), cobra.ShellCompDirectiveNoFileComp
}

// filterCompletions removes duplicates and keeps the values that start with
// what has been typed so far, ignoring case.
func filterCompletions(candidates []string, toComplete string) []string {
	var seen = map[string]bool{}
	var result []string
	var prefix string = strings.ToLower(toComplete)

	for _, candidate := range candidates {
		var value string = strings.SplitN(candidate, "\t", 2)[0]
		if seen[strings.ToLower(value)] || !strings.HasPrefix(strings.ToLower(value), prefix) {
			continue
		}
		seen[strings.ToLower(value)] = true
		result = append(result, candidate)
	}

	return result
}
