package subscription

import (
	"regexp"
	"slices"
	"sync"

	"github.com/dop251/goja"
)

type templateVersion struct {
	id      string
	version int64
}

type templateTransforms struct {
	patterns     []*regexp.Regexp
	program      *goja.Program
	script       string
	replacements []Replacement
}

var templatePrograms = struct {
	sync.Mutex
	entries map[templateVersion]*templateTransforms
	keys    [64]templateVersion
	next    int
}{entries: make(map[templateVersion]*templateTransforms)}

func compileTemplateTransforms(v Template) (*templateTransforms, error) {
	if len(v.Replacements) == 0 && v.Script == "" {
		return nil, nil
	}
	key := templateVersion{v.ID, v.Version}
	stored := key.id != "" && key.version > 0
	if stored {
		templatePrograms.Lock()
		entry := templatePrograms.entries[key]
		templatePrograms.Unlock()
		// Concurrent Stores (including restored snapshots) may use the same ID and version.
		if entry != nil && entry.script == v.Script && slices.Equal(entry.replacements, v.Replacements) {
			return entry, nil
		}
	}
	entry := &templateTransforms{script: v.Script, replacements: slices.Clone(v.Replacements)}
	for _, r := range v.Replacements {
		p, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, ErrInvalid
		}
		entry.patterns = append(entry.patterns, p)
	}
	if v.Script != "" {
		program, err := goja.Compile("template.js", scriptSource(v.Script), true)
		if err != nil {
			return nil, ErrInvalid
		}
		entry.program = program
	}
	if stored {
		templatePrograms.Lock()
		if _, present := templatePrograms.entries[key]; !present {
			delete(templatePrograms.entries, templatePrograms.keys[templatePrograms.next])
			templatePrograms.keys[templatePrograms.next] = key
			templatePrograms.next = (templatePrograms.next + 1) % len(templatePrograms.keys)
		}
		templatePrograms.entries[key] = entry
		templatePrograms.Unlock()
	}
	return entry, nil
}
