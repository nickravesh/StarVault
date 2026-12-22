package vault

import (
	"path/filepath"

	"starvault/core/readme"
)

// wordsBatch is how many READMEs are read before their words are stored.
const wordsBatch = 50

// readmeMayDiffer has the next pass read what's new for Find.
func (v *openVault) readmeMayDiffer() {
	v.mu.Lock()
	v.wordsDue = true
	v.mu.Unlock()
}

// startWords reads the READMEs that are new or changed, in the background,
// so that Find knows their words.
func (v *openVault) startWords() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.wordsDue || v.readingWords {
		return
	}
	v.wordsDue, v.readingWords = false, true
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		ok := v.readWords()
		v.mu.Lock()
		v.readingWords = false
		again := ok && v.wordsDue // something finished meanwhile
		if !ok {
			v.wordsDue = true // a later pass tries again
		}
		v.mu.Unlock()
		if again {
			v.kick()
		}
	}()
}

// readWords reads what's due, and reports whether it got to the end.
func (v *openVault) readWords() bool {
	for v.ctx.Err() == nil {
		docs, err := v.db.ReadmesDue(v.ctx, wordsBatch)
		if err != nil || !v.present() {
			return false
		}
		for i := range docs {
			// One that can't be read has no words until its repo changes.
			docs[i].Text, _ = readme.Text(filepath.Join(v.path, filepath.FromSlash(docs[i].Folder)))
		}
		// A drive that left while they were read looks like empty READMEs.
		if !v.present() {
			return false
		}
		rev, err := v.db.SetReadmes(v.ctx, docs)
		if err != nil {
			return false
		}
		if rev > 0 {
			v.s.changed(rev)
		}
		if len(docs) < wordsBatch {
			return true
		}
	}
	return false
}
