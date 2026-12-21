package interactive

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChoiceLabelPlacesDescriptionBelowTitle(t *testing.T) {
	assert.Equal(
		t,
		"Support prompt\nKey: support\n",
		choiceLabel(Choice[string]{
			Title:       "Support prompt",
			Description: "Key: support",
		}),
	)
	assert.Equal(
		t,
		"Support prompt",
		choiceLabel(Choice[string]{Title: "Support prompt"}),
	)
}

func TestFormThemeDoesNotRenderFieldSidebars(t *testing.T) {
	theme := formTheme()

	assert.Equal(t, "content", theme.Focused.Base.Render("content"))
	assert.Equal(t, "content", theme.Focused.Card.Render("content"))
	assert.Equal(t, "content", theme.Blurred.Base.Render("content"))
	assert.Equal(t, "content", theme.Blurred.Card.Render("content"))
}

func TestSelectUsesAlternateScreen(t *testing.T) {
	var output bytes.Buffer

	selected, canceled, err := Select(
		strings.NewReader("\r"),
		&output,
		"Choose",
		[]Choice[string]{{Title: "First", Value: "first"}},
	)

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, "first", selected)
	assert.Contains(t, output.String(), "\x1b[?1049h")
	assert.Contains(t, output.String(), "\x1b[?1049l")
}

// The first page loads inside the program, so the terminal shows a loading
// line instead of an empty screen while LaunchDarkly answers.
func TestSearchModelLoadsTheFirstPageInsideTheProgram(t *testing.T) {
	var offsets []int
	model := newSearchModel(SearchOptions[string]{
		SelectTitle: "Choose a tool",
		ItemName:    "tools",
		Fetch: func(_ string, _, offset int) ([]string, int, error) {
			offsets = append(offsets, offset)
			return []string{"search"}, 1, nil
		},
		Choice: func(value string) Choice[string] {
			return Choice[string]{Title: value, Value: value}
		},
	}, 25)

	command := model.Init()
	require.NotNil(t, command, "the first page is a command of the program")
	assert.Empty(t, offsets, "nothing loads before the program starts")
	assert.Contains(t, model.View(), "Loading tools…")

	_, command = model.Update(command())
	assert.Nil(t, command)
	assert.Equal(t, []int{0}, offsets)
	assert.Equal(t, []string{"search"}, model.items)
	assert.Contains(t, model.View(), "search")
	assert.NotContains(t, model.View(), "Loading tools…")
}

// Escape cancels a load, so a slow or failing request does not trap the user.
func TestSearchModelEscapeCancelsTheFirstLoad(t *testing.T) {
	model := newSearchModel(SearchOptions[string]{
		SelectTitle: "Choose a tool",
		ItemName:    "tools",
		Fetch: func(string, int, int) ([]string, int, error) {
			return []string{"search"}, 1, nil
		},
		Choice: func(value string) Choice[string] {
			return Choice[string]{Title: value, Value: value}
		},
	}, 25)
	require.NotNil(t, model.Init())
	assert.Contains(t, model.View(), "esc cancel")

	_, command := model.Update(tea.KeyMsg{Type: tea.KeyEsc})

	require.NotNil(t, command, "the program quits")
	assert.True(t, model.canceled)
	assert.False(t, model.selected)
}

// loadedSearchModel returns a model whose first page has arrived.
func loadedSearchModel[T any](options SearchOptions[T], items []T, totalCount, pageSize int) *searchModel[T] {
	model := newSearchModel(options, pageSize)
	_, _ = model.Update(searchPage[T]{items: items, totalCount: totalCount})
	return model
}

func TestSearchModelUsesBackendForSlashSearch(t *testing.T) {
	var queries []string
	model := loadedSearchModel(SearchOptions[string]{
		SearchTitle:       "Search projects",
		SearchPlaceholder: "Name or key",
		SelectTitle:       "Choose a project",
		ItemName:          "projects",
		Fetch: func(query string, _, _ int) ([]string, int, error) {
			queries = append(queries, query)
			return []string{"support"}, 1, nil
		},
		Choice: func(value string) Choice[string] {
			return Choice[string]{Title: "Support", Description: value, Value: value}
		},
	}, []string{"alpha"}, 1, 25)

	_, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	require.NotNil(t, command)
	assert.True(t, model.searching)

	model.input.SetValue("support")
	_, command = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	require.NotNil(t, command)
	assert.Empty(t, queries)

	_, command = model.Update(command())
	assert.Nil(t, command)
	assert.Equal(t, []string{"support"}, queries)
	assert.Equal(t, []string{"support"}, model.items)

	_, command = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	require.NotNil(t, command)
	assert.True(t, model.selected)
	assert.Equal(t, "support", model.value)
}

func TestSearchModelLoadsTheNextBackendPage(t *testing.T) {
	var offsets []int
	model := loadedSearchModel(SearchOptions[string]{
		SelectTitle: "Choose",
		ItemName:    "items",
		Fetch: func(_ string, _, offset int) ([]string, int, error) {
			offsets = append(offsets, offset)
			return []string{"third"}, 3, nil
		},
		Choice: func(value string) Choice[string] {
			return Choice[string]{Title: value, Value: value}
		},
	}, []string{"first", "second"}, 3, 2)
	model.list.Select(2)

	_, command := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	require.NotNil(t, command)
	_, _ = model.Update(command())

	assert.Equal(t, []int{2}, offsets)
	assert.Equal(t, []string{"first", "second", "third"}, model.items)
	assert.False(t, model.hasMore)
	assert.Equal(t, 2, model.list.Index())
}

func variationChoices() []Choice[string] {
	return []Choice[string]{
		{Title: "Support agent", Description: "support-agent", Value: "support-agent"},
		{Title: "Billing agent", Description: "billing-agent", Value: "billing-agent"},
		{Title: "Refunds", Description: "refunds", Value: "refunds"},
	}
}

// press sends keys to model. It also runs the commands that the keys return,
// so that a filter applies as it does in a running program. It returns the
// command of the last key.
func press(model tea.Model, keys ...tea.KeyMsg) tea.Cmd {
	var command tea.Cmd
	for _, key := range keys {
		_, command = model.Update(key)
		for _, message := range run(command) {
			if _, quit := message.(tea.QuitMsg); !quit {
				_, _ = model.Update(message)
			}
		}
	}
	return command
}

// run returns the messages of command. It skips a command that waits, such
// as a cursor blink.
func run(command tea.Cmd) []tea.Msg {
	if command == nil {
		return nil
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- command() }()
	select {
	case message := <-result:
		if batch, ok := message.(tea.BatchMsg); ok {
			var messages []tea.Msg
			for _, inner := range batch {
				messages = append(messages, run(inner)...)
			}
			return messages
		}
		if message == nil {
			return nil
		}
		return []tea.Msg{message}
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

var (
	enterKey = tea.KeyMsg{Type: tea.KeyEnter}
	downKey  = tea.KeyMsg{Type: tea.KeyDown}
	upKey    = tea.KeyMsg{Type: tea.KeyUp}
)

// Enter checks the highlighted variation, and Enter on the Submit row returns
// the checked variations.
func TestMultiSelectEnterChecksRowsAndSubmitReturnsThem(t *testing.T) {
	selected, canceled, err := MultiSelect(
		strings.NewReader("\x1b[B\r\x1b[B\x1b[B\r"),
		&bytes.Buffer{},
		"Select prompt variations",
		"Choose one or more variations to write.",
		variationChoices(),
	)

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, []string{"billing-agent"}, selected)
}

func TestMultiSelectEnterOnACheckedRowUnchecksIt(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, enterKey, downKey, enterKey, upKey, enterKey)

	assert.Equal(t, []string{"billing-agent"}, model.values())
}

// The Submit row has no checkbox and counts the checked variations.
func TestMultiSelectSubmitRowCountsCheckedRows(t *testing.T) {
	model := newMultiSelectModel("Select prompt variations", "Choose one or more variations to write.", variationChoices())

	press(model, enterKey)

	view := model.View()
	assert.Contains(t, view, "Select prompt variations")
	assert.Contains(t, view, "Choose one or more variations to write.")
	assert.Contains(t, view, "[•] Support agent")
	assert.Contains(t, view, "[ ] Billing agent")
	assert.Contains(t, view, "Submit (1 selected)")
	assert.NotContains(t, view, "] Submit")
	assert.NotContains(t, view, "> Submit")
}

// A checked row and an unchecked row put the key in the same column.
func TestMultiSelectAlignsTheKeyBelowTheTitle(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, enterKey)

	view := model.View()
	assert.Contains(t, view, "\n      support-agent ")
	assert.Contains(t, view, "\n      billing-agent ")
}

func TestMultiSelectSubmitWithNothingCheckedStaysOpen(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	command := press(model, downKey, downKey, downKey, enterKey)

	assert.Nil(t, command, "the picker stays open")
	assert.False(t, model.submitted)
	assert.Contains(t, model.View(), "select at least one resource")

	press(model, upKey, enterKey)
	assert.NotContains(t, model.View(), "select at least one resource")
}

func TestMultiSelectXAlsoChecksRows(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}}, downKey, enterKey)

	assert.Equal(t, []string{"support-agent", "billing-agent"}, model.values())
}

var spaceKey = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}

// Space submits the checked rows from any row.
func TestMultiSelectSpaceSubmits(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	command := press(model, downKey, enterKey, upKey, spaceKey)

	require.NotNil(t, command, "the program quits")
	assert.True(t, model.submitted)
	assert.Equal(t, []string{"billing-agent"}, model.values())
}

func TestMultiSelectSpaceWithNothingCheckedStaysOpen(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	command := press(model, spaceKey)

	assert.Nil(t, command, "the picker stays open")
	assert.False(t, model.submitted)
	assert.Contains(t, model.View(), "select at least one resource")
}

// While the user types a filter, space is part of the filter.
func TestMultiSelectSpaceTypesIntoTheFilter(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, downKey, enterKey, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}}, spaceKey)

	assert.False(t, model.submitted)
	assert.Equal(t, " ", model.list.FilterValue())
}

func manyChoices(count int) []Choice[string] {
	choices := make([]Choice[string], 0, count)
	for index := range count {
		key := fmt.Sprintf("variation-%02d", index)
		choices = append(choices, Choice[string]{Title: key, Description: key, Value: key})
	}
	return choices
}

// If rows do not fit, an arrow below the rows counts the variations below.
func TestMultiSelectShowsHowManyVariationsAreBelow(t *testing.T) {
	model := newMultiSelectModel("Select", "", manyChoices(12))
	perPage := model.list.Paginator.PerPage
	require.Less(t, perPage, 12)

	view := model.View()
	assert.Contains(t, view, fmt.Sprintf("↓ %d more", 12-perPage))
	assert.NotContains(t, view, "•••", "the arrow replaces the page dots")

	for range 13 {
		press(model, downKey)
	}
	assert.NotContains(t, model.View(), " more")
	assert.Contains(t, model.View(), "> Submit")
}

// If only the Submit row is below, the arrow names it.
func TestMultiSelectArrowNamesAHiddenSubmitRow(t *testing.T) {
	model := newMultiSelectModel("Select", "", manyChoices(12))
	perPage := model.list.Paginator.PerPage
	model = newMultiSelectModel("Select", "", manyChoices(perPage))

	assert.Contains(t, model.View(), "↓ Submit")
}

func TestMultiSelectFitsWithoutAnArrow(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	view := model.View()
	assert.NotContains(t, view, " more")
	assert.NotContains(t, view, "↓ Submit")
}

func TestMultiSelectTabDoesNotSubmit(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	command := press(model, enterKey, tea.KeyMsg{Type: tea.KeyTab})

	assert.Nil(t, command)
	assert.False(t, model.submitted)
}

func TestMultiSelectEscapeCancels(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	command := press(model, enterKey, tea.KeyMsg{Type: tea.KeyEsc})

	require.NotNil(t, command, "the program quits")
	assert.True(t, model.canceled)
	assert.False(t, model.submitted)
}

func TestMultiSelectCtrlASelectsAll(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyCtrlA})
	assert.Equal(t, []string{"support-agent", "billing-agent", "refunds"}, model.values())

	press(model, tea.KeyMsg{Type: tea.KeyCtrlA})
	assert.Empty(t, model.values())
}

// A filter narrows the variations but keeps the Submit row.
func TestMultiSelectFilterKeepsTheSubmitRow(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, character := range "refund" {
		press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{character}})
	}
	press(model, enterKey, enterKey, downKey)

	view := model.View()
	assert.NotContains(t, view, "Billing agent")
	assert.Contains(t, view, "Submit (1 selected)")
	assert.Equal(t, []string{"refunds"}, model.values())

	command := press(model, enterKey)
	require.NotNil(t, command, "Submit returns the checked rows")
	assert.True(t, model.submitted)
}

func TestMultiSelectHelpLineNamesTheKeys(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	help := lineWith(t, model.View(), "enter select")
	assert.True(t, strings.HasPrefix(help, "enter select"), "the help line starts at the left edge: %q", help)
	assert.Contains(t, help, "space submit")
	assert.Contains(t, help, "/ filter")
	assert.Contains(t, help, "ctrl+a select all")
}

// lineWith returns the first line of view that contains text.
func lineWith(t *testing.T, view, text string) string {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, text) {
			return strings.TrimRight(line, " ")
		}
	}
	t.Fatalf("no line contains %q in:\n%s", text, view)
	return ""
}

// The picker keeps the layout of the huh multiple select that it replaced.
func TestMultiSelectKeepsTheHuhLayout(t *testing.T) {
	model := newMultiSelectModel("Select prompt variations", "Choose one or more variations to write.", variationChoices())

	lines := strings.Split(model.View(), "\n")
	require.Greater(t, len(lines), 3)
	assert.Equal(t, "Select prompt variations", strings.TrimRight(lines[0], " "))
	assert.Equal(t, "Choose one or more variations to write.", strings.TrimRight(lines[1], " "))
	assert.True(t, strings.HasPrefix(lines[2], "> [ ] Support agent"), "the rows start below the description: %q", lines[2])
}

// As in huh, an error marks the title and takes the place of the help line.
func TestMultiSelectErrorTakesThePlaceOfTheHelpLine(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, spaceKey)

	view := model.View()
	assert.True(t, strings.HasPrefix(view, "Select *"), "the title has an error mark")
	assert.Contains(t, view, " * select at least one resource")
	assert.NotContains(t, view, "enter select")
}

// As in huh, the filter takes the place of the title.
func TestMultiSelectFilterShowsInTheTitleLine(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	assert.True(t, strings.HasPrefix(model.View(), "/r"), "the filter is on the title line")

	press(model, enterKey)
	assert.True(t, strings.HasPrefix(model.View(), "Select/r"), "the title shows the applied filter")
}

// While a filter is active, escape clears the filter, so the help line does
// not offer cancel.
func TestMultiSelectHelpLineDropsCancelWhileFiltered(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}}, enterKey)

	assert.Contains(t, model.View(), "esc clear filter")
	assert.NotContains(t, model.View(), "esc cancel")
}

// The huh multiple select had no full help, so question mark does nothing.
func TestMultiSelectQuestionMarkDoesNothing(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())
	before := model.View()

	command := press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})

	assert.Nil(t, command)
	assert.False(t, model.list.Help.ShowAll)
	assert.Equal(t, before, model.View())
}

// While the user types a filter, the keys go to the filter. So the help line
// names only the keys that end the filter.
func TestMultiSelectHelpLineWhileTypingAFilter(t *testing.T) {
	model := newMultiSelectModel("Select", "", variationChoices())

	press(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})

	help := lineWith(t, model.View(), "set filter")
	assert.Equal(t, "enter set filter • esc clear filter", help)
}

// A select with a placeholder starts on the placeholder, and Enter there
// asks again. The first real choice needs one step down.
func TestSelectInlineWithPlaceholderDoesNotPreselectAChoice(t *testing.T) {
	choices := []Choice[string]{{Title: "Use LaunchDarkly", Value: "launchdarkly"}, {Title: "Use local", Value: "local"}}

	value, canceled, err := SelectInlineWithPlaceholder(
		context.Background(), strings.NewReader("\r\x1b[B\r"), &bytes.Buffer{}, "Choose", "Choose a side", choices,
	)

	require.NoError(t, err)
	assert.False(t, canceled)
	assert.Equal(t, "launchdarkly", value, "Enter on the placeholder does nothing, Down and Enter choose the first option")
}
