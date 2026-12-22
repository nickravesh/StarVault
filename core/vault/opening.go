package vault

import (
	"slices"

	"starvault/core/domain"
	"starvault/core/platform"
)

// Openers lists the apps a repo can be opened with, the one Open uses first:
// what the user chose in Settings, or the first editor found.
func (s *Service) Openers() []platform.Opener {
	st := s.readSettings()
	all := s.cfg.Opener.Openers()
	if c, err := platform.ParseCommand(st.OpenCommand); err == nil {
		all = append(all, platform.Opener{ID: platform.CustomOpener, Name: c.Name()})
	}
	return chosenFirst(all, st.Opener)
}

// Terminals lists the terminals a repo's folder can be opened in, the one
// OpenTerminal uses first.
func (s *Service) Terminals() []platform.Opener {
	return chosenFirst(s.cfg.Opener.Terminals(), s.readSettings().Terminal)
}

// chosenFirst moves the chosen app to the front. One that's no longer
// installed isn't in the list, so the usual one stays first.
func chosenFirst(all []platform.Opener, id string) []platform.Opener {
	if i := slices.IndexFunc(all, func(o platform.Opener) bool { return o.ID == id }); i > 0 {
		o := all[i]
		all = slices.Insert(slices.Delete(all, i, i+1), 0, o)
	}
	return all
}

// openFolder opens a folder with an opener from Openers.
func (s *Service) openFolder(opener, path string) *domain.Problem {
	var err error
	if opener == platform.CustomOpener {
		var c platform.Command
		if c, err = platform.ParseCommand(s.readSettings().OpenCommand); err == nil {
			err = s.cfg.Opener.Run(c, path)
		}
	} else {
		err = s.cfg.Opener.Open(opener, path)
	}
	if err != nil {
		return domain.NewProblem(domain.CodeOpenFailed, domain.ScopeRepo, "StarVault couldn't open that app.", err.Error())
	}
	return nil
}

// checkOpening checks the opening part of a settings change before any of
// it is saved.
func (s *Service) checkOpening(p SettingsPatch) *domain.Problem {
	bad := func(sentence, detail string) *domain.Problem {
		return domain.NewProblem(domain.CodeInvalidSetting, domain.ScopeInput, sentence, detail)
	}
	command := s.readSettings().OpenCommand
	if p.OpenCommand != nil {
		command = *p.OpenCommand
	}
	custom := p.Opener != nil && *p.Opener == platform.CustomOpener
	if custom || (p.OpenCommand != nil && command != "") {
		if _, err := platform.ParseCommand(command); err != nil {
			return bad("That command won't work: "+err.Error()+".", command)
		}
	}
	known := func(all []platform.Opener, id string) bool {
		return id == "" || slices.ContainsFunc(all, func(o platform.Opener) bool { return o.ID == id })
	}
	if p.Opener != nil && !custom && !known(s.cfg.Opener.Openers(), *p.Opener) {
		return bad("That app isn't installed.", *p.Opener)
	}
	if p.Terminal != nil && !known(s.cfg.Opener.Terminals(), *p.Terminal) {
		return bad("That terminal isn't installed.", *p.Terminal)
	}
	return nil
}
