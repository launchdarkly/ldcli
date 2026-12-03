package interactive

import (
	"bytes"
	"strings"
	"testing"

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
