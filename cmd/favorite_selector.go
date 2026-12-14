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
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/mattn/go-isatty"
)

// favoriteSelectorModel renders the favorites as a go-pretty table and lets the
// user move a cursor, jump to a row by number, filter by typing, and select.
type favoriteSelectorModel struct {
	favs    []Favorite
	columns favoriteColumns

	visible   []int  // indexes into favs that match the filter
	cursor    int    // position within visible
	numBuf    string // accumulates typed digits for jump-to-row
	filter    string
	filtering bool
	chosen    int // selected index into favs, or -1 if none
	quitting  bool

	caption string // action text, e.g. "Select a favorite to add"
	config  string // config file path, shown in the help line
}

func newFavoriteSelectorModel(caption, config string, favs []Favorite) favoriteSelectorModel {
	m := favoriteSelectorModel{
		favs:    favs,
		columns: newFavoriteColumns(favs),
		chosen:  -1,
		caption: caption,
		config:  config,
	}
	m.applyFilter()
	return m
}

// favoriteMatches reports whether the favorite's text, alias or description
// contains the filter, ignoring case.
func favoriteMatches(f Favorite, filter string) bool {
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		return true
	}

	for _, value := range []string{f.Favorite, f.Alias, f.Description} {
		if strings.Contains(strings.ToLower(value), filter) {
			return true
		}
	}
	return false
}

func (m *favoriteSelectorModel) applyFilter() {
	m.visible = m.visible[:0]
	for i, f := range m.favs {
		if favoriteMatches(f, m.filter) {
			m.visible = append(m.visible, i)
		}
	}

	if m.cursor >= len(m.visible) {
		m.cursor = len(m.visible) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// renderTable builds the table with the cursor row highlighted, using the same
// column layout as showFavoritesTable.
func (m favoriteSelectorModel) renderTable() string {
	t := table.NewWriter()
	t.AppendHeader(m.columns.header())

	style := table.StyleDefault
	style.Format.Header = text.FormatUpper
	t.SetStyle(style)

	t.SetColumnConfigs([]table.ColumnConfig{
		{Number: 1, WidthMin: 3, WidthMax: 3},
		{Number: m.columns.requireNoteColumn(), WidthMin: 13, WidthMax: 13},
	})

	for _, i := range m.visible {
		t.AppendRow(m.columns.row(i+1, m.favs[i]))
	}

	// The "#" column is 1-based while the indexes are 0-based.
	var highlighted int = -1
	if len(m.visible) > 0 {
		highlighted = m.visible[m.cursor] + 1
	}
	t.SetRowPainter(func(row table.Row) text.Colors {
		if len(row) > 0 {
			if num, ok := row[0].(int); ok && num == highlighted {
				return text.Colors{text.BgBlue, text.FgHiWhite}
			}
		}
		return text.Colors{}
	})

	return t.Render()
}

func (m favoriteSelectorModel) Init() tea.Cmd { return nil }

func (m favoriteSelectorModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	switch key.String() {
	case "ctrl+c":
		m.quitting = true
		return m, tea.Quit

	case "up":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil

	case "down":
		if m.cursor < len(m.visible)-1 {
			m.cursor++
		}
		return m, nil

	case "enter":
		if m.numBuf != "" {
			// Typed row numbers are 1-based and refer to the full list.
			if n, err := strconv.Atoi(m.numBuf); err == nil {
				for pos, i := range m.visible {
					if i == n-1 {
						m.cursor = pos
					}
				}
			}
			m.numBuf = ""
			return m, nil
		}
		if len(m.visible) == 0 {
			return m, nil
		}
		m.chosen = m.visible[m.cursor]
		m.quitting = true
		return m, tea.Quit

	case "backspace":
		if m.filtering && m.filter != "" {
			m.filter = m.filter[:len(m.filter)-1]
			m.applyFilter()
		} else if m.numBuf != "" {
			m.numBuf = m.numBuf[:len(m.numBuf)-1]
		}
		return m, nil

	case "esc":
		if m.filtering {
			m.filtering = false
			m.filter = ""
			m.applyFilter()
			return m, nil
		}
		m.quitting = true
		return m, tea.Quit
	}

	if m.filtering {
		if key.Type == tea.KeySpace {
			m.filter += " "
		} else if key.Type == tea.KeyRunes {
			m.filter += string(key.Runes)
		} else {
			return m, nil
		}
		m.cursor = 0
		m.applyFilter()
		return m, nil
	}

	switch key.String() {
	case "q":
		m.quitting = true
		return m, tea.Quit

	case "k":
		if m.cursor > 0 {
			m.cursor--
		}

	case "j":
		if m.cursor < len(m.visible)-1 {
			m.cursor++
		}

	case "/":
		m.filtering = true
		m.numBuf = ""

	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		m.numBuf += key.String()
	}

	return m, nil
}

func (m favoriteSelectorModel) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder
	b.WriteString(m.renderTable())
	b.WriteString("\n")
	b.WriteString(m.helpLine())
	b.WriteString("\n")
	return b.String()
}

func (m favoriteSelectorModel) helpLine() string {
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("241"))

	keys := "up/down: navigate - enter: select - type a number + enter: jump - /: filter - q/esc: cancel"
	if m.filtering {
		keys = "filter: " + m.filter + "_  (type to filter, enter to select, esc to clear)"
	} else if m.numBuf != "" {
		keys = "jump to row: " + m.numBuf + "  (enter to go, backspace to edit)"
	}

	var b strings.Builder
	header := m.caption
	if m.config != "" {
		if header != "" {
			header += "  "
		}
		header += "(config: " + m.config + ")"
	}
	if header != "" {
		b.WriteString(dim.Render(header))
		b.WriteString("\n")
	}
	b.WriteString(dim.Render(keys))
	return b.String()
}

// selectFavorite launches the interactive favorites selector and returns the
// chosen index along with ok=true. On cancel it returns (-1, false).
func selectFavorite(caption, config string, favs []Favorite) (int, bool, error) {
	if !interactiveTerminal() {
		return -1, false, errNotATerminal
	}

	m := newFavoriteSelectorModel(caption, config, favs)

	// No alt screen, so the table stays in the scrollback.
	p := tea.NewProgram(m)

	final, err := runTUI(p)
	if err != nil {
		return -1, false, err
	}

	fm, ok := final.(favoriteSelectorModel)
	if !ok || fm.chosen < 0 {
		return -1, false, nil
	}
	return fm.chosen, true, nil
}

// interactiveTerminal reports whether stdin/stdout are a real terminal.
func interactiveTerminal() bool {
	return isatty.IsTerminal(os.Stdout.Fd()) && isatty.IsTerminal(os.Stdin.Fd())
}

// resolveFavorite finds a favorite by its 1-based number, its alias, its exact
// project+task, or a unique partial match, and returns its 0-based index.
func resolveFavorite(value string, favs []Favorite) (int, error) {
	value = strings.TrimSpace(value)

	if n, err := strconv.Atoi(value); err == nil {
		if n < 1 || n > len(favs) {
			return -1, fmt.Errorf("Favorite[%d] not found, there are %d favorites", n, len(favs))
		}
		return n - 1, nil
	}

	for i, f := range favs {
		if strings.EqualFold(f.Alias, value) {
			return i, nil
		}
	}

	for i, f := range favs {
		if strings.EqualFold(f.Favorite, value) {
			return i, nil
		}
	}

	var matches []int
	for i, f := range favs {
		if favoriteMatches(f, value) {
			matches = append(matches, i)
		}
	}

	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return -1, fmt.Errorf("no favorite matches '%s'", value)
	default:
		var names []string
		for _, i := range matches {
			names = append(names, favs[i].Favorite)
		}
		return -1, fmt.Errorf("'%s' matches more than one favorite: %s", value, strings.Join(names, ", "))
	}
}
