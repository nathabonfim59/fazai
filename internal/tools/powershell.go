package tools

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// What run_command does to a command for Windows PowerShell 5.1, the named second shell on Windows.
// The rules are here, without a build tag; shell_windows.go finds the program.

// powerShellTitle is how an approval names the shell.
const powerShellTitle = "Windows PowerShell"

// powerShellLimit is how long a script may run when the agent doesn't say. Loading a module counts too:
// Az.Accounts took 17 s on a fast machine, and finding it by one of its commands up to 36 s.
const powerShellLimit = 2 * time.Minute

// powerShellLate follows "Timed out". A name that isn't built in makes PowerShell read the modules it
// knows nothing of yet, and some every time: AWSPowerShell alone took 18 s on a fast machine. From
// outside that looks like a command that hangs.
const powerShellLate = "PowerShell may still have been looking through this computer's modules for a command, which can take long, " +
	"above all for a name that doesn't exist. Check the names; for a command from an installed module, start with Import-Module and its name, or give more time with timeout_seconds."

// lookAlikes are the characters PowerShell reads as another one (CharTraits.cs in its source). Text
// that seems to be inside quotes can end at one of them and run on as commands, and the person who
// is asked can't be expected to know that.
var lookAlikes = map[rune]string{
	'\u2018': "a single quote", '\u2019': "a single quote", '\u201a': "a single quote", '\u201b': "a single quote",
	'\u201c': "a double quote", '\u201d': "a double quote", '\u201e': "a double quote",
	'\u2013': "a hyphen", '\u2014': "a hyphen", '\u2015': "a hyphen",
}

// powerShellText is the text to approve and run for what the agent gave, or why it can't run.
func powerShellText(s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if strings.ContainsAny(s, "\r\x00") {
		return "", errors.New("the command has a lone carriage return or a NUL byte: separate lines with \\n")
	}
	for i, r := range s {
		if as, ok := lookAlikes[r]; ok {
			return "", fmt.Errorf("PowerShell reads the character %c (U+%04X, line %d) as %s, so the command isn't what it looks like: "+
				"write the plain character, or [char]0x%04x where the text needs this one", r, r, 1+strings.Count(s[:i], "\n"), as, r)
		}
	}
	return s, nil
}

// powerShellFirst runs before the approved text: modules from these folders only, UTF-8 output, which a
// company's Constrained Language Mode may refuse, and no progress records in the error output.
// Without the first, a module in the user's Documents could give a command's name another meaning. It
// comes first and nothing here is a command: looking one up searches the folders of that moment, and
// can take many seconds where there are many modules.
func powerShellFirst(modules []string) string {
	path := strings.ReplaceAll(strings.Join(modules, ";"), "'", "''")
	return "$env:PSModulePath='" + path + "';$ProgressPreference='SilentlyContinue';" +
		"try{[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);$OutputEncoding=[Console]::OutputEncoding}catch{};\n"
}

// powerShellLast runs after it and passes the exit code on. It starts on a line of its own with a
// semicolon, and has no quotes and only closed brackets: a text that ends in the middle of
// something is then a syntax error, and none of it runs, instead of taking this in.
const powerShellLast = "\n;if(!$?){if($LASTEXITCODE){exit $LASTEXITCODE};exit 1};exit 0"

// powerShellArgv is the only argv that may start PowerShell. It leaves the user's execution policy as
// it is, and has no -EncodedCommand, which would hide the command from the computer's own logs.
func powerShellArgv(exe string, modules []string, text string) []string {
	return []string{exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", powerShellFirst(modules) + text + powerShellLast}
}

// isPowerShellArgv reports whether argv is exactly what powerShellArgv builds for a text that
// powerShellText lets through.
func isPowerShellArgv(argv []string, exe string, modules []string) bool {
	if len(argv) != 6 {
		return false
	}
	text, ok := strings.CutPrefix(argv[5], powerShellFirst(modules))
	if !ok {
		return false
	}
	if text, ok = strings.CutSuffix(text, powerShellLast); !ok {
		return false
	}
	same, err := powerShellText(text)
	return err == nil && same == text && slices.Equal(argv, powerShellArgv(exe, modules, text))
}
