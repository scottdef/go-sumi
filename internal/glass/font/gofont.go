package font

import (
	_ "embed"
	"sync"
)

// The Go fonts, embedded as strings so they stay in the binary's
// read-only data rather than being copied to the heap (gofont/README).
var (
	//go:embed gofont/Go-Regular.ttf
	goRegular string
	//go:embed gofont/Go-Bold.ttf
	goBold string
	//go:embed gofont/Go-Italic.ttf
	goItalic string
	//go:embed gofont/Go-Bold-Italic.ttf
	goBoldItalic string
	//go:embed gofont/Go-Mono.ttf
	goMono string
	//go:embed gofont/Go-Mono-Bold.ttf
	goMonoBold string
	//go:embed gofont/Go-Mono-Italic.ttf
	goMonoItalic string
	//go:embed gofont/Go-Mono-Bold-Italic.ttf
	goMonoBoldItalic string
	//go:embed gofont/LICENSE
	goLicense string
)

// License is the embedded fonts' license, which a binary that carries
// them must reproduce.
func License() string { return goLicense }

// Style picks one of a family's four faces.
type Style struct{ Bold, Italic bool }

// Set is the fonts glass draws with: a proportional family and a
// monospaced one, each in four styles.
type Set struct {
	Sans, Mono [4]*Font // index: bold<<1 | italic
}

// Pick returns the font for mono or not, and style.
func (s *Set) Pick(mono bool, st Style) *Font {
	i := 0
	if st.Bold {
		i |= 2
	}
	if st.Italic {
		i |= 1
	}
	if mono {
		return s.Mono[i]
	}
	return s.Sans[i]
}

var (
	goOnce sync.Once
	goSet  *Set
	goErr  error
)

// Go returns the embedded Go fonts, parsed once.
func Go() (*Set, error) {
	goOnce.Do(func() {
		s := &Set{}
		for i, src := range [8]string{goRegular, goItalic, goBold, goBoldItalic,
			goMono, goMonoItalic, goMonoBold, goMonoBoldItalic} {
			f, err := ParseString(src)
			if err != nil {
				goErr = err
				return
			}
			if i < 4 {
				s.Sans[i] = f
			} else {
				s.Mono[i-4] = f
			}
		}
		goSet = s
	})
	return goSet, goErr
}
