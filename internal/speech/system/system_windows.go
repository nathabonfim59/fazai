package system

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/nathabonfim59/fazai/internal/speech"
	"github.com/nathabonfim59/fazai/internal/winsys"
)

// Vtable slots, in declaration order of sapi.idl (IUnknown is 0-2).
const (
	// ISpObjectToken, after ISpDataKey's 12 methods
	slotTokenSetID = 15
	// ISpVoice, after ISpNotifySource's 7 methods and ISpEventSource's 3
	slotSetVoice      = 18
	slotSpeak         = 20
	slotSetRate       = 28
	slotSetVolume     = 30
	slotWaitUntilDone = 32
)

// SPEAKFLAGS from sapi.idl.
const (
	spfAsync            = 1 << 0
	spfPurgeBeforeSpeak = 1 << 1
	spfIsNotXML         = 1 << 4
)

const sFalse = 1 // WaitUntilDone's answer when the time is up

// Class and interface IDs from sapi.idl.
var (
	clsidSpVoice       = windows.GUID{Data1: 0x96749377, Data2: 0x3391, Data3: 0x11d2, Data4: [8]byte{0x9e, 0xe3, 0x00, 0xc0, 0x4f, 0x79, 0x73, 0x96}}
	iidISpVoice        = windows.GUID{Data1: 0x6c44df74, Data2: 0x72b9, Data3: 0x4992, Data4: [8]byte{0xa1, 0xec, 0xef, 0x99, 0x6e, 0x04, 0x22, 0xd4}}
	clsidSpObjectToken = windows.GUID{Data1: 0xef411752, Data2: 0x3736, Data3: 0x4cb4, Data4: [8]byte{0x9c, 0x8c, 0x8e, 0xf4, 0xcc, 0xb5, 0x8e, 0xfe}}
	iidISpObjectToken  = windows.GUID{Data1: 0x14056589, Data2: 0xe16c, Data3: 0x11d2, Data4: [8]byte{0xbb, 0x90, 0x00, 0xc0, 0x4f, 0x8e, 0xe6, 0xc0}}
)

const (
	sapiVoicesKey    = `SOFTWARE\Microsoft\Speech\Voices\`
	oneCoreVoicesKey = `SOFTWARE\Microsoft\Speech_OneCore\Voices\`
	maxSAPIVoices    = 500

	sapiPoll    = 20 * time.Millisecond
	sapiConfirm = 3 * time.Second
)

const errNoSAPI = errNoVoices("Windows has no voice fazai can use. Add one in Settings, Time & language, Speech")

// sapi speaks through SAPI 5, which plays the sound itself.
type sapi struct{ w *sapiWorker }

func newPlayer() player { return &sapi{} }

func (s *sapi) status(ctx context.Context) error {
	cs, _, err := s.voices(ctx)
	if err == nil && len(cs) == 0 {
		err = errNoSAPI
	}
	return err
}

func (s *sapi) voices(context.Context) ([]candidate, int, error) {
	ts, systemDir, err := sapiTokens()
	if err != nil {
		return nil, 0, err
	}
	cs, hidden := sapiVoices(ts, systemDir)
	return cs, hidden, nil
}

// sapiTokens reads the registry rather than asking SAPI, whose own list loads the code of any
// program that adds voices to it, among them ones that ask a server what it offers.
func sapiTokens() ([]sapiToken, string, error) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, "", fmt.Errorf("find the Windows folder: %w", err)
	}
	var ts []sapiToken
	for _, from := range []struct {
		root    registry.Key
		name    string
		path    string
		oneCore bool
	}{
		{registry.LOCAL_MACHINE, `HKEY_LOCAL_MACHINE\`, sapiVoicesKey + `Tokens`, false},
		{registry.CURRENT_USER, `HKEY_CURRENT_USER\`, sapiVoicesKey + `Tokens`, false},
		{registry.LOCAL_MACHINE, `HKEY_LOCAL_MACHINE\`, oneCoreVoicesKey + `Tokens`, true},
	} {
		for _, key := range subkeys(from.root, from.path) {
			path := from.path + `\` + key
			ts = append(ts, sapiToken{
				id:      from.name + path,
				name:    regString(from.root, path, ""),
				langs:   regString(from.root, path+`\Attributes`, "Language"),
				engine:  engineOf(regString(from.root, path, "CLSID")),
				oneCore: from.oneCore,
			})
		}
	}
	return ts, systemDir, nil
}

func subkeys(root registry.Key, path string) []string {
	k, err := registry.OpenKey(root, path, registry.READ)
	if err != nil {
		return nil // no such list on this computer
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(maxSAPIVoices) // io.EOF when there are fewer
	return names
}

// regString is a string value with its variables filled in, or "".
func regString(root registry.Key, path, value string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, kind, err := k.GetStringValue(value)
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		if s, err = registry.ExpandString(s); err != nil {
			return ""
		}
	}
	return s
}

// engineOf finds the DLL that COM loads for a class, in the view that COM uses: this user's
// classes go before the computer's.
func engineOf(clsid string) string {
	id, err := windows.GUIDFromString(clsid)
	if err != nil {
		return ""
	}
	class := `CLSID\` + id.String()
	if k, err := registry.OpenKey(registry.CLASSES_ROOT, class+`\TreatAs`, registry.QUERY_VALUE); err == nil {
		k.Close()
		return "" // another class answers for it
	}
	return regString(registry.CLASSES_ROOT, class+`\InprocServer32`, "")
}

func (s *sapi) speak(stop, kill context.Context, u speech.Utterance) error {
	// Read again for every line, since what a class loads can change.
	ts, systemDir, err := sapiTokens()
	if err != nil {
		return err
	}
	cs, _ := sapiVoices(ts, systemDir)
	v, err := choose(cs, u, errNoSAPI)
	if err != nil {
		return err
	}
	job := sapiJob{
		stop: stop, text: u.Text, rate: sapiRate(speedOf(u)), volume: volumeOf(u),
		done: make(chan error, 1),
	}
	for _, t := range ts {
		if t.key() == v.ID && windowsEngine(t.engine, systemDir) {
			job.token = t.id
			break
		}
	}
	if s.w == nil {
		s.w = startSAPI()
	}
	s.w.jobs <- job // never blocks: a worker has one job at a time and room for it
	select {
	case err = <-job.done:
		var broken sapiBroken
		if errors.As(err, &broken) {
			s.rest() // the next line starts afresh
		}
		return err
	case <-kill.Done():
		// A call into SAPI that hangs can't be interrupted. Its thread is left to end by itself.
		s.rest()
		return errUnsure
	}
}

// rest ends the worker, which lets go of SAPI after its last job.
func (s *sapi) rest() {
	if s.w != nil {
		close(s.w.jobs)
		s.w = nil
	}
}

type sapiJob struct {
	stop         context.Context
	token, text  string
	rate, volume int
	done         chan error
}

// sapiBroken is a failure that may last as long as the voice object.
type sapiBroken struct{ error }

func (e sapiBroken) Unwrap() error { return e.error }

// sapiWorker owns the voice object, on one OS thread.
type sapiWorker struct{ jobs chan sapiJob }

func startSAPI() *sapiWorker {
	w := &sapiWorker{jobs: make(chan sapiJob, 1)}
	go w.run()
	return w
}

func (w *sapiWorker) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	voice, end, err := openSAPI()
	if err == nil {
		defer end()
	}
	for job := range w.jobs {
		if err != nil {
			job.done <- sapiBroken{fmt.Errorf("the Windows voice didn't start: %w", err)}
			continue
		}
		job.done <- speakSAPI(voice, job)
	}
}

func openSAPI() (winsys.Object, func(), error) {
	uninit, err := winsys.InitCOM()
	if err != nil {
		return 0, nil, err
	}
	voice, err := winsys.CreateInstance(&clsidSpVoice, &iidISpVoice)
	if err != nil {
		uninit()
		return 0, nil, err
	}
	return voice, func() { winsys.Release(voice); uninit() }, nil
}

func speakSAPI(voice winsys.Object, job sapiJob) error {
	fail := func(what string, hr winsys.HRESULT) error {
		return sapiBroken{fmt.Errorf("Windows couldn't play the voice: %w", winsys.Check(what, hr))}
	}
	if err := setSAPIVoice(voice, job.token); err != nil {
		return sapiBroken{fmt.Errorf("Windows couldn't load the voice: %w", err)}
	}
	// ABI: SetRate(long) and SetVolume(USHORT).
	if hr := winsys.Call(voice, slotSetRate, uintptr(job.rate)); hr.Failed() {
		return fail("set the speed", hr)
	}
	if hr := winsys.Call(voice, slotSetVolume, uintptr(job.volume)); hr.Failed() {
		return fail("set the volume", hr)
	}
	if job.stop.Err() != nil {
		return speech.ErrStopped
	}
	// plainText let no NUL through, so the text ends where it should.
	text := append(utf16.Encode([]rune(job.text)), 0)
	// ABI: Speak(LPCWSTR text, DWORD flags, ULONG* number); number may be NULL. SAPI copies the
	// text of an asynchronous call; it is kept alive to the end all the same.
	hr := winsys.Call(voice, slotSpeak, uintptr(unsafe.Pointer(&text[0])), spfAsync|spfIsNotXML, 0)
	defer runtime.KeepAlive(text)
	if hr.Failed() {
		return fail("speak", hr)
	}
	limit := time.Now().Add(longest(job.text))
	for {
		switch done, err := waitSAPI(voice, sapiPoll); {
		case err != nil:
			hushSAPI(voice)
			return sapiBroken{fmt.Errorf("Windows couldn't play the voice: %w", err)}
		case done:
			return nil
		}
		if job.stop.Err() != nil {
			if !hushSAPI(voice) {
				return errUnsure
			}
			return speech.ErrStopped
		}
		if time.Now().After(limit) {
			hushSAPI(voice)
			return sapiBroken{errors.New("the Windows voice didn't finish")}
		}
	}
}

// setSAPIVoice makes the voice object use a registry token.
func setSAPIVoice(voice winsys.Object, id string) error {
	path, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return fmt.Errorf("voice path: %w", err)
	}
	token, err := winsys.CreateInstance(&clsidSpObjectToken, &iidISpObjectToken)
	if err != nil {
		return err
	}
	defer winsys.Release(token)
	// ABI: SetId(LPCWSTR category, LPCWSTR token, BOOL create); no category is needed with a whole
	// path, and create is FALSE.
	if hr := winsys.Call(token, slotTokenSetID, 0, uintptr(unsafe.Pointer(path)), 0); hr.Failed() {
		return winsys.Check("find the voice", hr)
	}
	// ABI: SetVoice(ISpObjectToken*) takes its own reference.
	return winsys.Check("set the voice", winsys.Call(voice, slotSetVoice, uintptr(token)))
}

// waitSAPI waits for the end of what plays, up to d.
func waitSAPI(voice winsys.Object, d time.Duration) (bool, error) {
	// ABI: WaitUntilDone(ULONG milliseconds) is S_OK when all was spoken, S_FALSE when time is up.
	hr := winsys.Call(voice, slotWaitUntilDone, uintptr(d.Milliseconds()))
	return hr != sFalse, winsys.Check("wait for the end", hr)
}

// hushSAPI stops the sound and drops what is waiting, and reports whether that is certain.
func hushSAPI(voice winsys.Object) bool {
	if winsys.Call(voice, slotSpeak, 0, spfPurgeBeforeSpeak, 0).Failed() {
		return false
	}
	done, err := waitSAPI(voice, sapiConfirm)
	return done && err == nil
}
