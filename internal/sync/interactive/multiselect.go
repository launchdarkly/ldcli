package interactive

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const noSelectionMessage = "select at least one resource"

var (
	errorColor     = lipgloss.AdaptiveColor{Light: "1", Dark: "9"}
	toggleKey      = key.NewBinding(key.WithKeys("enter", "x"), key.WithHelp("enter", "select"))
	submitKey      = key.NewBinding(key.WithKeys(" "), key.WithHelp("space", "submit"))
	selectAllKey   = key.NewBinding(key.WithKeys("ctrl+a"), key.WithHelp("ctrl+a", "select all"))
	cancelKey      = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))
	forceCancelKey = key.NewBinding(key.WithKeys("ctrl+c"))
)

// multiSelectItem is one row of the picker. The Submit row has no choice.
type multiSelectItem struct {
	index  int
	submit bool
	filter string
}

func (item multiSelectItem) FilterValue() string { return item.filter }

// multiSelectModel is a checklist. Enter checks or unchecks the highlighted
// row. Space, or Enter on the last row, submits the checked rows.
type multiSelectModel[T any] struct {
	title       string
	description string
	choices     []Choice[T]
	checked     []bool
	list        list.Model
	err         string
	submitted   bool
	canceled    bool
}

// MultiSelect asks the user to choose one or more values.
func MultiSelect[T any](input io.Reader, output io.Writer, title, description string, choices []Choice[T]) ([]T, bool, error) {
	if len(choices) == 0 {
		return nil, false, nil
	}

	program := tea.NewProgram(
		newMultiSelectModel(title, description, choices),
		tea.WithAltScreen(),
		tea.WithReportFocus(),
		tea.WithInput(input),
		tea.WithOutput(output),
	)
	final, err := program.Run()
	if err != nil {
		return nil, false, err
	}
	result, ok := final.(*multiSelectModel[T])
	if !ok {
		return nil, false, errors.New("multiple selector returned an unexpected result")
	}
	if !result.submitted {
		return nil, true, nil
	}
	return result.values(), false, nil
}

func newMultiSelectModel[T any](title, description string, choices []Choice[T]) *multiSelectModel[T] {
	model := &multiSelectModel[T]{
		title:       title,
		description: description,
		choices:     choices,
		checked:     make([]bool, len(choices)),
	}

	items := make([]list.Item, 0, len(choices)+1)
	for index, choice := range choices {
		items = append(items, multiSelectItem{index: index, filter: choice.Title + " " + choice.Description})
	}
	items = append(items, multiSelectItem{submit: true})

	selector := list.New(items, multiSelectDelegate[T]{model: model}, 80, selectionHeight)
	selector.SetShowTitle(false)
	selector.SetShowStatusBar(false)
	// The footer shows the help and an arrow instead of the page dots.
	selector.SetShowPagination(false)
	selector.SetShowHelp(false)
	selector.DisableQuitKeybindings()
	selector.Filter = keepSubmitRow(len(items) - 1)
	selector.FilterInput.PromptStyle = lipgloss.NewStyle().Foreground(formAccent)
	selector.FilterInput.Cursor.Style = lipgloss.NewStyle().Foreground(formAccent)
	selector.AdditionalShortHelpKeys = func() []key.Binding {
		if model.list.FilterState() != list.Unfiltered {
			return []key.Binding{toggleKey, submitKey, selectAllKey}
		}
		return []key.Binding{toggleKey, submitKey, selectAllKey, cancelKey}
	}
	model.list = selector
	return model
}

// keepSubmitRow filters the choices and always keeps the Submit row last.
func keepSubmitRow(submitIndex int) list.FilterFunc {
	return func(term string, targets []string) []list.Rank {
		ranks := slices.DeleteFunc(list.DefaultFilter(term, targets), func(rank list.Rank) bool {
			return rank.Index == submitIndex
		})
		return append(ranks, list.Rank{Index: submitIndex})
	}
}

func (model *multiSelectModel[T]) Init() tea.Cmd {
	return nil
}

func (model *multiSelectModel[T]) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		model.list.SetSize(message.Width, min(message.Height-model.headerHeight()-footerHeight, selectionHeight))
		return model, nil
	case tea.KeyMsg:
		if key.Matches(message, forceCancelKey) {
			model.canceled = true
			return model, tea.Quit
		}
		// While the user types a filter, every key goes to the filter.
		if model.list.FilterState() == list.Filtering {
			break
		}
		switch {
		case key.Matches(message, cancelKey) && model.list.FilterState() == list.Unfiltered:
			model.canceled = true
			return model, tea.Quit
		case key.Matches(message, toggleKey):
			return model.choose()
		case key.Matches(message, submitKey):
			return model.submit()
		case key.Matches(message, selectAllKey):
			model.toggleAll()
			return model, nil
		}
	}

	var command tea.Cmd
	model.list, command = model.list.Update(message)
	return model, command
}

// choose checks or unchecks the highlighted row. On the Submit row, it
// submits.
func (model *multiSelectModel[T]) choose() (tea.Model, tea.Cmd) {
	item, ok := model.list.SelectedItem().(multiSelectItem)
	if !ok {
		return model, nil
	}
	if item.submit {
		return model.submit()
	}
	model.checked[item.index] = !model.checked[item.index]
	model.err = ""
	return model, nil
}

// submit returns the checked rows. If no row is checked, the picker shows an
// error and stays open.
func (model *multiSelectModel[T]) submit() (tea.Model, tea.Cmd) {
	if model.count() == 0 {
		model.err = noSelectionMessage
		return model, nil
	}
	model.submitted = true
	return model, tea.Quit
}

// toggleAll checks every row. If every row is checked, it unchecks them.
func (model *multiSelectModel[T]) toggleAll() {
	all := model.count() != len(model.checked)
	for index := range model.checked {
		model.checked[index] = all
	}
	if all {
		model.err = ""
	}
}

func (model *multiSelectModel[T]) count() int {
	count := 0
	for _, checked := range model.checked {
		if checked {
			count++
		}
	}
	return count
}

// values returns the checked values in the order of the choices.
func (model *multiSelectModel[T]) values() []T {
	values := make([]T, 0, model.count())
	for index, checked := range model.checked {
		if checked {
			values = append(values, model.choices[index].Value)
		}
	}
	return values
}

func (model *multiSelectModel[T]) header() string {
	header := lipgloss.NewStyle().Foreground(formAccent).Bold(true).Render(model.title) + "\n"
	if model.description != "" {
		header += lipgloss.NewStyle().Faint(true).Render(model.description) + "\n"
	}
	if model.err != "" {
		header += lipgloss.NewStyle().Foreground(errorColor).Render("* "+model.err) + "\n"
	}
	return header
}

func (model *multiSelectModel[T]) headerHeight() int {
	return lipgloss.Height(model.header()) + 1
}

// footerHeight is the arrow line and the help line below the rows.
const footerHeight = 2

func (model *multiSelectModel[T]) View() string {
	help := model.list.Styles.HelpStyle.Render(model.list.Help.View(model.list))
	return model.header() + model.list.View() + "\n" + model.moreBelow() + "\n" + help
}

// moreBelow tells the user how many variations are below the visible rows.
// If only the Submit row is below, it names that row. If nothing is below, it
// is empty, so that the layout does not move.
func (model *multiSelectModel[T]) moreBelow() string {
	visible := model.list.VisibleItems()
	_, end := model.list.Paginator.GetSliceBounds(len(visible))
	below := visible[end:]
	if len(below) == 0 {
		return ""
	}
	text := "↓ Submit"
	if count := len(below) - 1; count > 0 {
		text = fmt.Sprintf("↓ %d more", count)
	}
	return lipgloss.NewStyle().Faint(true).PaddingLeft(2).Render(text)
}

// multiSelectDelegate draws a checkbox row for each choice and a plain row for
// Submit.
type multiSelectDelegate[T any] struct {
	model *multiSelectModel[T]
}

func (multiSelectDelegate[T]) Height() int                         { return 2 }
func (multiSelectDelegate[T]) Spacing() int                        { return 1 }
func (multiSelectDelegate[T]) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (delegate multiSelectDelegate[T]) Render(output io.Writer, selector list.Model, index int, listItem list.Item) {
	item, ok := listItem.(multiSelectItem)
	if !ok {
		return
	}
	cursor := index == selector.Index()
	style := lipgloss.NewStyle()
	if cursor {
		style = style.Foreground(formAccent)
	}
	prefix := "  "
	if cursor {
		prefix = "> "
	}

	if item.submit {
		_, _ = fmt.Fprint(output, style.Render(fmt.Sprintf("%sSubmit (%d selected)", prefix, delegate.model.count())))
		return
	}

	choice := delegate.model.choices[item.index]
	box := "[ ] "
	if delegate.model.checked[item.index] {
		box = "[•] "
	}
	lines := []string{style.Render(prefix + box + choice.Title)}
	if choice.Description != "" {
		lines = append(lines, lipgloss.NewStyle().Faint(true).Render(strings.Repeat(" ", lipgloss.Width(prefix+box))+choice.Description))
	}
	_, _ = fmt.Fprint(output, strings.Join(lines, "\n"))
}
