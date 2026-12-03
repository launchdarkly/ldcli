package interactive

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

const noSelectionMessage = "select at least one resource"

var (
	toggleKey      = key.NewBinding(key.WithKeys("enter", "x"), key.WithHelp("enter", "select"))
	submitKey      = key.NewBinding(key.WithKeys(" "), key.WithHelp("space", "submit"))
	selectAllKey   = key.NewBinding(key.WithKeys("ctrl+a"), key.WithHelp("ctrl+a", "select all"))
	cancelKey      = key.NewBinding(key.WithKeys("esc"))
	forceCancelKey = key.NewBinding(key.WithKeys("ctrl+c"))

	// These bindings only label the help line, in the words of the huh
	// multiple select. The list handles these keys, not Update.
	upHelp          = key.NewBinding(key.WithKeys("up"), key.WithHelp("↑", "up"))
	downHelp        = key.NewBinding(key.WithKeys("down"), key.WithHelp("↓", "down"))
	filterHelp      = key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter"))
	applyFilterHelp = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "set filter"))
	clearFilterHelp = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear filter"))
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
	theme       *huh.Theme
	help        help.Model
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
		theme:       formTheme(),
		help:        help.New(),
	}

	items := make([]list.Item, 0, len(choices)+1)
	for index, choice := range choices {
		items = append(items, multiSelectItem{index: index, filter: choice.Title + " " + choice.Description})
	}
	items = append(items, multiSelectItem{submit: true})

	selector := list.New(items, multiSelectDelegate[T]{model: model}, 80, selectionHeight)
	// The model draws the title, the filter, the help line, and an arrow
	// instead of the page dots, as the huh multiple select did.
	selector.SetShowTitle(false)
	selector.SetShowFilter(false)
	selector.SetShowStatusBar(false)
	selector.SetShowPagination(false)
	selector.SetShowHelp(false)
	selector.DisableQuitKeybindings()
	// The help line is always short, so the list has no full help key. A
	// binding without keys never matches, also after the list enables it.
	selector.KeyMap.ShowFullHelp = key.NewBinding()
	selector.KeyMap.CloseFullHelp = key.NewBinding()
	selector.Filter = keepSubmitRow(len(items) - 1)
	selector.FilterInput.Prompt = "/"
	selector.FilterInput.PromptStyle = lipgloss.NewStyle().Foreground(formAccent)
	selector.FilterInput.Cursor.Style = lipgloss.NewStyle().Foreground(formAccent)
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

// header is the title line and the description. As in huh, the filter takes
// the place of the title, and an error puts a mark after the title.
func (model *multiSelectModel[T]) header() string {
	styles := model.theme.Focused
	var title string
	switch model.list.FilterState() {
	case list.Filtering:
		title = model.list.FilterInput.View()
	case list.FilterApplied:
		title = styles.Title.Render(model.title) + styles.Description.Render("/"+model.list.FilterValue())
	default:
		title = styles.Title.Render(model.title)
	}
	if model.err != "" {
		title += styles.ErrorIndicator.String()
	}
	header := title + "\n"
	if model.description != "" {
		header += styles.Description.Render(model.description) + "\n"
	}
	return header
}

func (model *multiSelectModel[T]) headerHeight() int {
	return lipgloss.Height(model.header())
}

// footerHeight is the arrow line, an empty line, and the help line.
const footerHeight = 3

// footer is the help line. As in huh, an error takes its place.
func (model *multiSelectModel[T]) footer() string {
	if model.err != "" {
		return model.theme.Focused.ErrorMessage.Render(model.err)
	}
	// While the user types a filter, every key goes to the filter. Only
	// these two keys end it.
	if model.list.FilterState() == list.Filtering {
		return model.help.ShortHelpView([]key.Binding{applyFilterHelp, clearFilterHelp})
	}
	bindings := []key.Binding{toggleKey, upHelp, downHelp}
	switch model.list.FilterState() {
	case list.FilterApplied:
		bindings = append(bindings, filterHelp, clearFilterHelp)
	default:
		bindings = append(bindings, filterHelp)
	}
	bindings = append(bindings, submitKey, selectAllKey)
	return model.help.ShortHelpView(bindings)
}

func (model *multiSelectModel[T]) View() string {
	view := model.header() + model.list.View() + "\n"
	if more := model.moreBelow(); more != "" {
		view += more + "\n"
	}
	return view + "\n" + model.footer()
}

// moreBelow tells the user how many variations are below the visible rows.
// If only the Submit row is below, it names that row. If nothing is below, it
// is empty.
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
	return model.theme.Focused.Description.PaddingLeft(2).Render(text)
}

// multiSelectDelegate draws a checkbox row for each choice and a plain row for
// Submit, with the styles of the huh multiple select.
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
	styles := delegate.model.theme.Focused
	selectorWidth := lipgloss.Width(styles.MultiSelectSelector.String())
	cursor := strings.Repeat(" ", selectorWidth)
	if index == selector.Index() {
		cursor = styles.MultiSelectSelector.String()
	}

	if item.submit {
		label := fmt.Sprintf("Submit (%d selected)", delegate.model.count())
		_, _ = fmt.Fprint(output, cursor+styles.UnselectedOption.Render(label))
		return
	}

	choice := delegate.model.choices[item.index]
	label := choice.Title
	if choice.Description != "" {
		label += "\n" + choice.Description
	}
	prefix, option := styles.UnselectedPrefix, styles.UnselectedOption
	if delegate.model.checked[item.index] {
		prefix, option = styles.SelectedPrefix, styles.SelectedOption
	}
	_, _ = fmt.Fprint(output, lipgloss.JoinHorizontal(lipgloss.Top, cursor, prefix.String(), option.Render(label)))
}
