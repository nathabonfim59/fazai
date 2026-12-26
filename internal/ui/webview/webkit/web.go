package webkit

// Rect is a rectangle in points, from the top left of a window's content.
type Rect struct{ X, Y, W, H float64 }

// Settings are what a page's web view is made with. Every rule in them comes from Go; a view
// that can't follow one of them isn't made.
type Settings struct {
	Scheme string // the one address space the page has, answered by Request
	Policy string // the content policy every document gets, whatever its answer says
	Script string // run in every frame before the page's own scripts
	// Off are WebKit's names of features to turn off. One this WebKit doesn't have is fine, except
	// those in Must.
	Off, Must []string
	// Radius rounds the corners of the window's content, in points.
	Radius float64
}

// Events is what a page asks and tells, on the main thread. All of them are needed.
type Events struct {
	// Navigate decides on going to uri, in the page's own frame or in one inside it.
	Navigate func(uri string, main bool) bool
	// Response decides on showing the answer that came for uri.
	Response func(uri string) bool
	Finished func()
	Failed   func(uri, why string)
	Gone     func() // the page's process ended

	// Take decides on a message before it is copied. ours is one of a string from the page's own
	// frame; anything else is only counted.
	Take    func(size int, ours bool) bool
	Message func(string)
	Called  func() // follows each Receive and Ping

	// Request is answered with Respond, Data and Finish, or with Refuse, until Dropped.
	Request func(task uint64, method, uri, span string)
	Dropped func(task uint64)
}

// Complete reports that nothing is missing.
func (e Events) Complete() bool {
	return e.Navigate != nil && e.Response != nil && e.Finished != nil && e.Failed != nil && e.Gone != nil &&
		e.Take != nil && e.Message != nil && e.Called != nil && e.Request != nil && e.Dropped != nil
}

// Web is one web view and the process behind it, gone for good after Close.
type Web interface {
	Load(uri string) error
	Receive(data string) error
	Ping() error
	Respond(task uint64, status int, headers map[string]string) bool
	Data(task uint64, b []byte) bool
	Finish(task uint64)
	Refuse(task uint64)
	Place(at Rect) error
	Show(on bool)
	Focus()
	Blur()
	HoldMenus(on bool)
	// Mute keeps the pointer from the page, which believes it left.
	Mute(on bool)
	// Memory is what the processes that work for the page use, in bytes; 0 before there are any.
	Memory() (int64, error)
	Close()
}

// Maker makes a web view, hidden and without a place.
type Maker func(Settings, Events) (Web, error)
