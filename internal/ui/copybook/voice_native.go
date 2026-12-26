package copybook

import "fmt"

// Copy of the voices in the Windows and macOS settings windows. The rest of its words are the
// Linux page's.
const (
	SettingsSpeakNativeHint   Key = "System voice (suggested): the voices this computer already has, in English and Portuguese. fazai never changes this by itself."
	SettingsVoiceNoneEnglish  Key = "No English voice was found, so the steps aren't read. Add one in the system's own speech settings, then look again."
	SettingsVoiceNonePort     Key = "No Portuguese voice was found, so answers in Portuguese aren't read. Add one in the system's own speech settings, then look again."
	SettingsVoiceTestEnglish  Key = "Test the English voice"
	SettingsVoiceTestPort     Key = "Test the Portuguese voice"
	SettingsSpeakTestModel    Key = "Test the local model"
	SettingsSpeakStopDownload Key = "Cancel the download"
)

// SettingsSpeakLocalNative says what the local model brings and needs, before it is chosen.
func SettingsSpeakLocalNative(size int64, source string) string {
	return fmt.Sprintf("Local model: English only, %d MB, downloaded once from %s. It also needs the program fazai-voice, which fazai for Windows and macOS doesn't include.", megabytes(size), source)
}
