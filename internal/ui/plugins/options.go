package plugins

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nathabonfim59/fazai/internal/core"
	"github.com/nathabonfim59/fazai/internal/ui/copybook"
)

// Keys of what a user can change in an opened row. Each has its own state, so that one refusal
// never hides another.
func settingID(key string) string { return "setting/" + key }

func folderID(f core.PluginFolder) string {
	if f.Added {
		return "added/" + f.Path
	}
	return "asked/" + f.Path
}

const addFolderID = "add"

// pathList is a []string that can be compared: each path is ended by a zero byte, which no path
// can hold.
type pathList string

func listOf(paths []string) pathList {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte(0)
	}
	return pathList(b.String())
}

func (l pathList) paths() []string { return split(string(l)) }

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

// comparableValue turns a setting's value into one that == works on.
func comparableValue(v any) any {
	if paths, ok := v.([]string); ok {
		return listOf(paths)
	}
	return v
}

// option is the state of one setting or folder beyond what the list says.
type option struct {
	pending int // changes under way
	want    any // while pending: the last one
	failure string

	// Of a list of paths.
	adding            bool     // the last change was an edit, so what is new in the list is the user's
	fresh             []string // added while the page is there: never folded away
	showAll, showGone bool     // its folds that are open
}

func (e *entry) option(id string) *option {
	o := e.options[id]
	if o == nil {
		o = &option{}
		if e.options == nil {
			e.options = make(map[string]*option)
		}
		e.options[id] = o
	}
	return o
}

func (e *entry) setting(key string) *core.PluginSetting { return settingOf(e.info, key) }

func settingOf(info core.PluginInfo, key string) *core.PluginSetting {
	i := slices.IndexFunc(info.Settings, func(s core.PluginSetting) bool { return s.Key == key })
	if i < 0 {
		return nil
	}
	return &info.Settings[i]
}

// begin notes that the user set the option id to want, where truth is what the list says. It
// reports whether that is a change to make.
func (e *entry) begin(id string, truth, want any) bool {
	o := e.option(id)
	o.failure = ""
	if o.pending > 0 {
		truth = o.want
	}
	if truth == want {
		return false
	}
	o.pending++
	o.want = want
	return true
}

// set is the user changing a setting; a nil value goes back to the default.
func (m *model) set(id, key string, value any) (act bool) {
	e := m.find(id)
	if e == nil {
		return false
	}
	s := e.setting(key)
	if s == nil {
		return false
	}
	o := e.option(settingID(key))
	o.adding = false
	if value == nil {
		value = s.Default
		o.fresh = nil
	}
	return e.begin(settingID(key), comparableValue(s.Value), comparableValue(value))
}

// pathEdit is one change of a list of paths. It is applied to the list as it is when its turn
// comes, so that of two quick changes neither undoes the other, and a refused one takes nothing
// else with it.
type pathEdit struct {
	add    []string
	remove string // "" for none
}

func (c pathEdit) apply(list []string) []string {
	out := make([]string, 0, len(list)+len(c.add))
	for _, p := range list {
		if c.remove == "" || p != c.remove {
			out = append(out, p)
		}
	}
	for _, p := range c.add {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// edit is the user changing a list of paths.
func (m *model) edit(id, key string, c pathEdit) (act bool) {
	e := m.find(id)
	if e == nil {
		return false
	}
	s := e.setting(key)
	if s == nil {
		return false
	}
	truth := comparableValue(s.Value)
	shown, _ := truth.(pathList)
	o := e.option(settingID(key))
	o.adding = true
	o.fresh = c.apply(o.fresh)
	if o.pending > 0 {
		shown, _ = o.want.(pathList)
	}
	return e.begin(settingID(key), truth, listOf(c.apply(shown.paths())))
}

// editPaths makes the change off the GTK thread.
func editPaths(p core.Plugins, id, key string, c pathEdit) error {
	for _, i := range p.List() {
		if i.ID != id {
			continue
		}
		s := settingOf(i, key)
		if s == nil {
			break
		}
		old, _ := s.Value.([]string)
		next := c.apply(old)
		if slices.Equal(old, next) {
			return nil
		}
		return p.SetSetting(id, key, next)
	}
	return errors.New(copybook.Text(copybook.PluginsSettingGone))
}

// folder is the user switching a folder on or off, or removing one they added.
func (m *model) folder(id string, f core.PluginFolder, on bool) (act bool) {
	e := m.find(id)
	return e != nil && e.begin(folderID(f), f.On, on)
}

// addFolders is the user adding folders for reading.
func (m *model) addFolders(id string, paths []string) (act bool) {
	e := m.find(id)
	if e == nil || len(paths) == 0 {
		return false
	}
	e.option(addFolderID).adding = true
	return e.begin(addFolderID, pathList(""), listOf(paths))
}

// addFolders asks for each folder, so that a refused one doesn't keep the others out.
func addFolders(p core.Plugins, id string, paths []string) error {
	var refused []string
	for _, path := range paths {
		if err := p.SetFolder(id, path, true, false); err != nil {
			refused = append(refused, err.Error())
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return errors.New(strings.Join(refused, "\n"))
}

// refuse shows why something typed never became a change.
func (m *model) refuse(id, opt, why string) {
	if e := m.find(id); e != nil {
		e.option(opt).failure = why
	}
}

// settled ends the oldest change of an option. A newer value replaces an older one, so only the
// last one's failure matters; changes of a list are each on their own, and so are their failures.
func (m *model) settled(id, opt string, r result) {
	var before []string
	if e := m.find(id); e != nil {
		before = pathsOf(e.info, opt)
		o := e.option(opt)
		_, list := o.want.(pathList)
		o.pending = max(0, o.pending-1)
		if o.pending == 0 {
			o.want = nil
		}
		if r.failure != "" && (o.pending == 0 || list) {
			o.failure = r.failure
		}
	}
	m.setInfos(r.infos)
	// The host may have written an added path in another way.
	if e := m.find(id); e != nil && e.option(opt).adding {
		for _, p := range pathsOf(e.info, opt) {
			if !slices.Contains(before, p) {
				e.option(opt).fresh = append(e.option(opt).fresh, p)
			}
		}
	}
}

// pathsOf lists the paths that the option opt has added to.
func pathsOf(info core.PluginInfo, opt string) []string {
	if opt == addFolderID {
		var out []string
		for _, f := range info.Folders {
			if f.Added {
				out = append(out, f.Path)
			}
		}
		return out
	}
	for _, s := range info.Settings {
		if settingID(s.Key) == opt {
			paths, _ := s.Value.([]string)
			return paths
		}
	}
	return nil
}

// unfold opens or closes a fold of a list of paths: of those not on this computer, or of the many.
func (m *model) unfold(id, opt string, gone bool) {
	e := m.find(id)
	if e == nil {
		return
	}
	if o := e.option(opt); gone {
		o.showGone = !o.showGone
	} else {
		o.showAll = !o.showAll
	}
}

// prune forgets the options the plugin no longer has.
func (e *entry) prune() {
	live := map[string]bool{addFolderID: true}
	for _, s := range e.info.Settings {
		live[settingID(s.Key)] = true
	}
	for _, f := range e.info.Folders {
		live[folderID(f)] = true
	}
	for id, o := range e.options {
		if !live[id] && o.pending == 0 {
			delete(e.options, id)
		}
	}
}

// shape is what a control is built from; it is only built again when this changes. Every word of
// it is safe to show.
type shape struct {
	kind             core.PluginSettingType
	label, hint      string
	unit             string
	min, max, step   float64 // min and max of a slider
	values, captions string  // of a choice, each ended by a zero byte
	access           core.PathAccess
	files            bool
}

// settingView is one setting as it is drawn. It is comparable.
type settingView struct {
	key     string
	shape   shape
	value   any // bool, float64, string or pathList
	changed bool
	failure string

	missing, fresh    pathList // of a list of paths
	showAll, showGone bool
}

// pathsView is a list of paths as it is drawn: a setting's, or the folders of a plugin.
type pathsView struct {
	about   string // what being in the list means, "" when nothing
	warn    bool   // about is a warning
	lines   []pathLine
	total   int        // how many there are when some fold away, else 0
	all     bool       // and they are shown now
	gone    []pathLine // allowed, but not on this computer
	opened  bool       // the ones gone are shown
	adds    bool       // more can be added
	files   bool       // files are added, else folders
	write   bool       // adding lets the plugin change them too
	failure string
}

// pathLine is one path. It is comparable.
type pathLine struct {
	id      string
	path    string // safe to show
	note    string // a warning about this one only
	asked   bool   // it has a switch, else it can be removed
	on      bool
	failure string
	missing bool // not on this computer
	fresh   bool // the user just added it
}

const (
	foldOver = 6 // a list with more paths than this folds
	foldTo   = 5
)

// fill shares lines out over the list and its two folds. A line with something to say about it
// never folds away.
func (w *pathsView) fill(lines []pathLine, all, opened bool) {
	w.opened = opened
	for _, l := range lines {
		if l.missing && !l.fresh && l.failure == "" {
			w.gone = append(w.gone, l)
		} else {
			w.lines = append(w.lines, l)
		}
	}
	if len(w.lines) <= foldOver {
		return
	}
	var short []pathLine
	for i, l := range w.lines {
		if i < foldTo || l.fresh || l.note != "" || l.failure != "" {
			short = append(short, l)
		}
	}
	if len(short) == len(w.lines) {
		return
	}
	w.total, w.all = len(w.lines), all
	if !all {
		w.lines = short
	}
}

// optionsView is what an opened row shows before what the plugin may do.
type optionsView struct {
	settings   []settingView
	hasFolders bool
	folders    pathsView
}

func (e *entry) optionsView() optionsView {
	var v optionsView
	for _, s := range e.info.Settings {
		o := e.option(settingID(s.Key))
		w := settingView{key: s.Key, value: comparableValue(s.Value), failure: visibleLines(o.failure), shape: shape{
			kind: s.Type, label: visible(s.Label), hint: visible(s.Hint), unit: visible(s.Unit), step: s.Step,
			access: s.Access, files: s.Files,
		}, missing: listOf(s.Missing), fresh: listOf(o.fresh), showAll: o.showAll, showGone: o.showGone}
		if o.pending > 0 {
			w.value = o.want
		}
		w.changed = w.value != comparableValue(s.Default)
		if s.Min != nil {
			w.shape.min = *s.Min
		}
		if s.Max != nil {
			w.shape.max = *s.Max
		}
		for _, c := range s.Choices {
			caption := visible(c.Label)
			if caption == "" {
				caption = visible(c.Value)
			}
			w.shape.values += c.Value + "\x00"
			w.shape.captions += caption + "\x00"
		}
		v.settings = append(v.settings, w)
	}

	v.hasFolders = e.info.TakesFolders || len(e.info.Folders) > 0
	v.folders = pathsView{about: copybook.Text(copybook.PluginsCanRead), adds: e.info.TakesFolders,
		failure: visibleLines(e.option(addFolderID).failure)}
	list := e.option(addFolderID)
	var folders []pathLine
	for _, f := range e.info.Folders {
		o := e.option(folderID(f))
		w := pathLine{id: folderID(f), path: visible(f.Path), asked: !f.Added, on: f.On, failure: visibleLines(o.failure),
			fresh: f.Added && slices.Contains(list.fresh, f.Path)}
		if on, ok := o.want.(bool); ok && o.pending > 0 {
			w.on = on
		}
		if f.Added && !w.on {
			continue // being removed
		}
		if f.Write {
			w.note = copybook.Text(copybook.PluginsAlsoWrites)
		}
		folders = append(folders, w)
	}
	v.folders.fill(folders, list.showAll, list.showGone)
	return v
}

// pathsView is the list of a SettingPaths.
func (v settingView) pathsView() pathsView {
	w := pathsView{adds: true, files: v.shape.files, write: v.shape.access == core.PathWrite}
	switch v.shape.access {
	case core.PathRead:
		w.about = copybook.Text(copybook.PluginsCanRead)
	case core.PathWrite:
		w.about, w.warn = copybook.Text(copybook.PluginsCanWrite), true
	}
	list, _ := v.value.(pathList)
	missing, fresh := v.missing.paths(), v.fresh.paths()
	var lines []pathLine
	for _, p := range list.paths() {
		lines = append(lines, pathLine{id: p, path: visible(p), on: true,
			missing: slices.Contains(missing, p), fresh: slices.Contains(fresh, p)})
	}
	w.fill(lines, v.showAll, v.showGone)
	return w
}

func (s shape) choices() (values, captions []string) { return split(s.values), split(s.captions) }

func visibleLines(s string) string {
	if s == "" {
		return ""
	}
	return lines(strings.Split(s, "\n"))
}

// segmented reports whether the choices fit in one row of segments at the narrowest width.
func segmented(captions []string) bool {
	n := 0
	for _, c := range captions {
		n += utf8.RuneCountInString(c) + 3 // with a segment's padding
	}
	return n <= 34
}

// parseNumber reads what people type, with a decimal comma too. Its range is the host's to judge.
func parseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, ".") && strings.Count(s, ",") == 1 {
		s = strings.Replace(s, ",", ".", 1)
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func formatNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func withUnit(v float64, unit string) string {
	switch unit {
	case "":
		return formatNumber(v)
	case "%", "°":
		return formatNumber(v) + unit
	}
	return formatNumber(v) + " " + unit
}

// snap puts a dragged value on the slider's nearest step.
func (s shape) snap(v float64) float64 {
	v = min(max(v, s.min), s.max)
	if s.step > 0 {
		v = s.min + math.Round((v-s.min)/s.step)*s.step
		// 0.1 three times is 0.30000000000000004, which nobody chose.
		v = min(max(math.Round(v*1e9)/1e9, s.min), s.max)
	}
	return v
}

// apply runs a change of a setting or folder off the GTK thread, and reads the list after it.
func apply(p core.Plugins, do func(core.Plugins) error) result {
	var r result
	if err := do(p); err != nil {
		r.failure = err.Error()
	}
	r.infos = p.List()
	return r
}
