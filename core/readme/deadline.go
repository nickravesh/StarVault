package readme

import (
	"errors"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// renderTime is how long a README may take. A normal one takes a few
// milliseconds; some made for it (512 KB of "[a](") take minutes, because
// the parser reads the rest of the line again at every bracket.
const renderTime = time.Second

var errTooSlow = errors.New("the README takes too long to render")

var deadlineKey = parser.NewContextKey()

// deadline is a goldmark extension that gives up when time is up. The
// parser can't be cancelled, so this looks at the clock at each character
// that may start something inline, and panics; toHTML recovers.
type deadline struct{}

func (deadline) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(util.Prioritized(deadline{}, 0)))
}

func (deadline) Trigger() []byte { return []byte("[]!*_~`<&:\\") }

func (deadline) Parse(_ ast.Node, _ text.Reader, pc parser.Context) ast.Node {
	if t, ok := pc.Get(deadlineKey).(time.Time); ok && time.Now().After(t) {
		panic(errTooSlow)
	}
	return nil
}
