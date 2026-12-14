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
	"log"
	"os"

	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"khronos/internal/database"
	"khronos/internal/jira"
	"khronos/internal/models"
)

// showCmd represents the show command
var showCmd = &cobra.Command{
	Use:   "show",
	Short: constants.SHOW_SHORT_DESCRIPTION,
	Long:  constants.SHOW_LONG_DESCRIPTION,
	Run: func(cmd *cobra.Command, args []string) {
		runShow(cmd, args)
	},
}

var favorites bool
var statistics bool
var unpushed bool

type Configuration struct {
	DatabaseFilename string     `yaml:"database_file"`
	WeekStart        string     `yaml:"week_start"`
	RoundToMinutes   int        `yaml:"round_to_minutes"`
	Debug            bool       `yaml:"debug"`
	Favorites        []Favorite `yaml:"favorites"`
}

type Favorite struct {
	Favorite    string `yaml:"favorite"`
	Alias       string `yaml:"alias"`
	Description string `yaml:"description"`
	Ticket      string `yaml:"ticket"`
	RequireNote bool   `default:"false" yaml:"require_note"`
}

// favoriteColumns decides which optional columns a favorites table needs, so
// the plain table and the interactive selector render the same layout.
type favoriteColumns struct {
	alias       bool
	description bool
	ticket      bool
}

func newFavoriteColumns(favs []Favorite) favoriteColumns {
	var c favoriteColumns
	for _, f := range favs {
		c.alias = c.alias || len(f.Alias) > 0
		c.description = c.description || len(f.Description) > 0
		c.ticket = c.ticket || len(f.Ticket) > 0
	}
	return c
}

func (c favoriteColumns) header() table.Row {
	var row table.Row = table.Row{"#", constants.PROJECT_TASK}
	if c.alias {
		row = append(row, constants.ALIAS)
	}
	if c.description {
		row = append(row, constants.DESCRIPTION)
	}
	if c.ticket {
		row = append(row, constants.URL)
	}
	return append(row, constants.REQUIRE_NOTE_WITH_ASTERISK)
}

func (c favoriteColumns) row(num int, f Favorite) table.Row {
	var row table.Row = table.Row{num, f.Favorite}
	if c.alias {
		row = append(row, f.Alias)
	}
	if c.description {
		row = append(row, f.Description)
	}
	if c.ticket {
		row = append(row, jira.FormatJiraUrl(jira.JiraBrowseTicketUrl, f.Ticket))
	}
	return append(row, f.RequireNote)
}

// requireNoteColumn is the 1-based number of the last column.
func (c favoriteColumns) requireNoteColumn() int {
	return len(c.header())
}

func init() {
	showCmd.Flags().BoolVarP(&favorites, constants.FAVORITES, constants.EMPTY, false, "Show favorites")
	showCmd.Flags().BoolVarP(&statistics, constants.STATISTICS, constants.EMPTY, false, "Show statistics")
	showCmd.Flags().BoolVarP(&unpushed, constants.UNPUSHED, constants.EMPTY, false, "Show unpushed entries")
	rootCmd.AddCommand(showCmd)

	// Here you will define your flags and configuration settings.

	// Cobra supports Persistent Flags which will work for this command
	// and all subcommands, e.g.:
	// showCmd.PersistentFlags().String("foo", "", "A help for foo")

	// Cobra supports local flags which will only run when this command
	// is called directly, e.g.:
	// showCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}

func runShow(cmd *cobra.Command, _ []string) {
	// Get the --favorites flag.
	favorites, _ := cmd.Flags().GetBool(constants.FAVORITES)
	statistics, _ := cmd.Flags().GetBool(constants.STATISTICS)

	if favorites {
		showFavorites()
	}

	if statistics {
		showStatistics()
	}

	if unpushed {
		showUnpushedEntries()
	}
}

// loadFavorites reads and unmarshals the configuration file, returning the
// parsed favorites. Pulled out of showFavorites so both the interactive and
// non-interactive paths share one source of truth.
func loadFavorites() []Favorite {
	data, err := os.ReadFile(viper.ConfigFileUsed())
	if err != nil {
		log.Fatalf("%s: Error reading configuration file[%s]. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), viper.ConfigFileUsed(), err.Error())
		os.Exit(1)
	}

	var config Configuration
	err = yaml.Unmarshal(data, &config)
	if err != nil {
		log.Fatalf("%s: Error unmarshaling configuration file[%s]. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), viper.ConfigFileUsed(), err.Error())
		os.Exit(1)
	}

	return config.Favorites
}

// showFavorites either launches an interactive selector (when attached to a
// terminal) or falls back to the original go-pretty dump (when piped/redirected).
func showFavorites() {
	favs := loadFavorites()

	if len(favs) == 0 {
		log.Printf("No favorites found in configuration file[%s].\n", viper.ConfigFileUsed())
		return
	}

	showFavoritesTable(favs)
}

// showFavoritesTable is the original non-interactive rendering, preserved as the
// fallback for non-terminal output.
func showFavoritesTable(favs []Favorite) {
	var t table.Writer = table.NewWriter()

	log.Printf("Favorites found in configuration file[%s]:\n\n", viper.ConfigFileUsed())

	style := table.StyleDefault
	style.Format.Header = text.FormatUpper
	style.Size.WidthMin = terminalWidth
	style.Size.WidthMax = terminalWidth
	t.SetStyle(style)

	var columns favoriteColumns = newFavoriteColumns(favs)
	t.AppendHeader(columns.header())

	// Set a couple of the columns to fixed values.
	t.SetColumnConfigs([]table.ColumnConfig{
		{
			Number:   1,
			WidthMin: 3,
			WidthMax: 3,
		},
		{
			Number:   columns.requireNoteColumn(),
			WidthMin: 13,
			WidthMax: 13,
		},
	})

	// The "#" column is 1-based to match the interactive selector and the
	// --favorite flag.
	for i, f := range favs {
		t.AppendRow(columns.row(i+1, f))
	}

	log.Println(t.Render())
	log.Printf("\n%s\n", constants.MAY_BE_OVERRIDDEN_BY_GLOBAL_CONFIGURATION_SETTING)
}

func showStatistics() {
	db := database.New(viper.GetString(constants.DATABASE_FILE))
	var firstEntry models.Entry = db.GetFirstEntry()
	var lastEntry models.Entry = db.GetLastEntry()
	var count int64 = db.GetCountEntries()

	log.Printf("\n")

	var lastDateTime carbon.Carbon = *carbon.Parse(lastEntry.EntryDatetime)
	var firstDateTime carbon.Carbon = *carbon.Parse(firstEntry.EntryDatetime)
	var diff int64 = firstDateTime.DiffInSeconds(&lastDateTime)

	var t table.Writer = table.NewWriter()
	t.Style().Options.DrawBorder = false
	t.AppendHeader(table.Row{"Statistic", "Value"})
	t.AppendRow(table.Row{"First Entry", firstEntry.Dump(false, 0)})
	t.AppendRow(table.Row{"Last Entry", lastEntry.Dump(false, 0)})
	t.AppendRow(table.Row{"Total Records", count})
	t.AppendRow(table.Row{"Total Duration", secondsToHuman(diff, true)})
	log.Println(t.Render())
}

func showUnpushedEntries() {
	db := database.New(viper.GetString(constants.DATABASE_FILE))
	var entries []models.Entry = db.GetUnpushedEntries()
	if viper.GetBool(constants.DEBUG) {
		log.Printf("\n*****\nDumping what GetUnpushedEntries() returned...\n*****\n")
		for _, entry := range entries {
			log.Printf("UID[%d], Project[%s], Note[%#v], EntryDatetime[%s], Properties[%#v]\n",
				entry.Uid, entry.Project, entry.Note, entry.EntryDatetime, entry.GetPropertiesAsString())
		}
	}

	// Create and configure the table.
	var t table.Writer = table.NewWriter()
	SetReportTableStyle(t)

	t.AppendHeader(table.Row{constants.DATE_NORMAL_CASE, constants.PROJECT_NORMAL_CASE, constants.TASK_NORMAL_CASE, constants.NOTE_NORMAL_CASE})

	for _, entry := range entries {
		var entryDatetime carbon.Carbon = *carbon.Parse(entry.EntryDatetime).SetTimezone(carbon.Local)
		t.AppendRow(table.Row{
			entryDatetime.Format(constants.CARBON_DATE_FORMAT),
			entry.Project,
			entry.GetTasksAsString(),
			entry.Note})
	}

	// Render the table.
	log.Println(t.Render())
}
