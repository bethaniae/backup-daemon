// Package styles is Backup Manager's single style cheatsheet: the layout,
// text, control, row and panel bundles the shell and its pages share.
//
// Pages and components apply these with ui.Element.Style, e.g.
//
//	ui.Column().Style(styles.Page)
//	ui.Text("Recent activity").Style(styles.CardTitle)
//
// A bundle is made once at startup and composed by later attributes winning,
// so a one-off tweak stays at the call site: .Style(styles.Page, s.Gap(18)).
package styles

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// themeRadius follows the window's radius, so a compact or roomy theme keeps
// its own corners. It runs when the style binding is laid out, not at startup.
func themeRadius(scale float32) func() float32 {
	return func() float32 { return ui.Current().Theme().Radius * scale }
}

// Layout: the window, its sidebar and the page scaffolding.
var (
	Root       = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	Sidebar    = s.Of(s.Width(220), s.Padding(14, 16), s.Gap(10), s.Background(s.Palette.Surface))
	SidebarNav = s.Of(s.Grow(1), s.Background(s.Transparent))
	Content    = s.Of(s.Grow(1))

	Page       = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(10))
	PageSpaced = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(14))
	PageScroll = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20))

	Toolbar     = s.Of(s.Gap(10), s.Align(s.Center))
	ToolbarWide = s.Of(s.Gap(12))

	Split      = s.Of(s.Grow(1), s.Gap(16), s.Align(s.Stretch))
	SplitTight = s.Of(s.Grow(1), s.Gap(12), s.Align(s.Stretch))

	SidePane   = s.Of(s.Width(300), s.Gap(16))
	ListPane   = s.Of(s.Grow(2), s.Gap(6))
	DetailPane = s.Of(s.Grow(1), s.Gap(6))
	FilesPane  = s.Of(s.Grow(1), s.Gap(6))

	Stack      = s.Of(s.Gap(14))
	StackTight = s.Of(s.Gap(8))

	FieldRow   = s.Of(s.Gap(6))
	ControlRow = s.Of(s.Gap(8))
	MetaRow    = s.Of(s.Gap(8), s.Align(s.Center))

	ScrollGrow  = s.Of(s.Grow(1))
	Bounded     = s.Of(s.Grow(1), s.MinHeight(0))
	BoundedPane = s.Of(s.Grow(1), s.Gap(4))
	Grow        = s.Of(s.Grow(1))
	FillWidth   = s.Of(s.Width(s.Fill))
)

// Text: the shell's titles and the app's text hierarchy.
var (
	AppTitle = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	AppMeta  = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	AppBusy  = s.Of(s.FontSize(11), s.TextColor(s.Palette.Accent))

	PageTitle    = s.Of(s.FontSize(22), s.FontWeight(s.Bold))
	SectionTitle = s.Of(s.FontSize(16), s.FontWeight(s.Bold))
	CardTitle    = s.Of(s.FontSize(15), s.FontWeight(s.Bold))
	PaneTitle    = s.Of(s.FontWeight(s.Bold))
	Body         = s.Of(s.FontSize(15))

	Muted     = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	Danger    = s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger))
	Status    = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	SmallLink = s.Of(s.FontSize(11))
	TableCell = s.Of(s.SingleLine(true))
)

// Controls: inputs, progress and the shared select look.
var (
	ProgressSmall  = s.Of(s.Width(120))
	ProgressMedium = s.Of(s.Width(160))
	RecentTable    = s.Of(s.Height(260))
	NotesArea      = s.Of(s.Height(60))
	ExcludesArea   = s.Of(s.Height(76))

	RepoWide      = s.Of(s.Width(300))
	RepoNarrow    = s.Of(s.Width(260))
	PickerNarrow  = s.Of(s.Width(260))
	SelectTrigger = s.Of(
		s.Padding(6, 10),
		s.Radius(themeRadius(1)),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Surface),
	)
	SelectPopup = s.Of(
		s.Padding(4),
		s.Radius(themeRadius(2)),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Surface),
	)
	SelectOption      = s.Of(s.Padding(4, 10), s.Radius(themeRadius(1)))
	SelectLabel       = s.Of(s.Grow(1), s.SingleLine(true))
	SelectChevron     = s.Of(s.TextColor(s.Palette.TextMuted))
	SelectOptionTitle = s.Of(s.SingleLine(true))
	SelectOptionMeta  = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
)

// Rows: lists, tables and the file explorer.
var (
	Row        = s.Of(s.Padding(0, 8), s.Align(s.Center))
	RowHover   = s.Hover(s.Background(s.Palette.SurfaceHover))
	RowOneLine = s.Of(s.SingleLine(true))

	FileHeaderRow    = s.Of(s.Padding(2, 8))
	FileHeaderName   = s.Of(s.FontWeight(s.Bold), s.Grow(1))
	FileHeaderSize   = s.Of(s.FontWeight(s.Bold), s.Width(90), s.TextAlign(s.End))
	FileHeaderAction = s.Of(s.FontWeight(s.Bold), s.Width(104), s.TextAlign(s.End))
	FileRow          = s.Of(s.Padding(3, 8), s.Gap(8), s.Align(s.Center))
	FileName         = s.Of(s.Grow(1), s.SingleLine(true))
	FileKind         = s.Of(s.FontSize(11), s.Width(90), s.TextAlign(s.End), s.TextColor(s.Palette.TextMuted))
	FileBytes        = s.Of(s.FontSize(11), s.Width(90), s.TextAlign(s.End))
	FileActionGap    = s.Of(s.Width(104))
	ContentsItem     = s.Of(s.FontSize(12), s.SingleLine(true), s.Padding(2, 6))
)

// Panels and decorations.
var (
	Card   = s.Of(s.Padding(16), s.Radius(themeRadius(2)), s.Background(s.Palette.Surface))
	Mascot = s.Of(s.Height(76), s.Width(s.Fill))
)
