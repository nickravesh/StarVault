package platform

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

// CustomOpener is the id of the user's own command (Settings → Opening).
const CustomOpener = "custom"

// pathMark stands for the repo's folder in a command.
const pathMark = "{path}"

// Command is a command of the user's own that opens a folder. It's run as a
// program with arguments, never through a shell, so nothing in a folder's
// name can become a command (system design §5.2).
type Command struct {
	Program string // an absolute path
	Args    []string
}

// Name is what to call the command in a button.
func (c Command) Name() string {
	return strings.TrimSuffix(filepath.Base(c.Program), ".exe")
}

// ParseCommand reads a command as the user typed it: words separated by
// spaces, with quotes around those that contain some. A backslash is an
// ordinary character, because Windows paths are full of them. {path} is the
// folder; without it, the folder comes last.
func ParseCommand(s string) (Command, error) {
	words, err := splitWords(s)
	if err != nil {
		return Command{}, err
	}
	if len(words) == 0 {
		return Command{}, errors.New("the command is empty")
	}
	program, args := words[0], words[1:]
	if strings.Contains(program, pathMark) {
		// It would run whatever the repo has in its folder.
		return Command{}, errors.New("the first word must be the program, not " + pathMark)
	}
	if strings.ContainsAny(program, `/\`) && !filepath.IsAbs(program) {
		return Command{}, fmt.Errorf("give the full path of %s", program)
	}
	at, err := exec.LookPath(program)
	if err != nil {
		return Command{}, fmt.Errorf("there's no program called %s here; try its full path", program)
	}
	if !filepath.IsAbs(at) {
		return Command{}, fmt.Errorf("give the full path of %s", program)
	}
	if !strings.Contains(strings.Join(args, " "), pathMark) {
		args = append(args, pathMark)
	}
	return Command{Program: at, Args: args}, nil
}

// Run runs the command for a folder, which must be absolute.
func (c Command) Run(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("not an absolute path: %q", dir)
	}
	return start(c.Program, withPath(c.Args, dir)...)
}

// withPath puts the folder into arguments, each of which stays one argument.
func withPath(args []string, dir string) []string {
	if args == nil {
		return []string{dir}
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = strings.ReplaceAll(a, pathMark, dir)
	}
	return out
}

func splitWords(s string) ([]string, error) {
	var out []string
	var word strings.Builder
	in, quote := false, rune(0)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case unicode.IsSpace(r):
			if in {
				out = append(out, word.String())
				word.Reset()
				in = false
			}
		case unicode.IsControl(r):
			return nil, errors.New("the command contains a character that can't be typed")
		default:
			in = true
			word.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote isn't closed")
	}
	if in {
		out = append(out, word.String())
	}
	return out, nil
}
