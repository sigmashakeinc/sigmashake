package goengine

import "strings"

type knownVarMemo struct {
	done  bool
	texts []string
	set   knownVarSet
}

func (f checkHardBlocksCoreForms) knownVars(cmd string) ([]string, knownVarSet) {
	if f.kv == nil {
		return knownVarTexts(cmd)
	}
	if !f.kv.done {
		f.kv.texts, f.kv.set = knownVarTexts(cmd)
		f.kv.done = true
	}
	return f.kv.texts, f.kv.set
}

func checkHardBlocksCoreStepKnownVars(tool, cmd string, f checkHardBlocksCoreForms, tainted bool) bool {
	if tainted || !isShellTool(tool) || strings.IndexByte(cmd, '$') < 0 {
		return false
	}
	texts := knownVarNameTexts(tool, cmd, f)
	for _, t := range texts {
		tf := checkHardBlocksCoreMakeForms("", t)
		if checkHardBlocksCoreStepNames(tf) || checkHardBlocksCoreStepWrite(tool, t, "", tf, false) {
			return true
		}
	}
	return false
}

func knownVarNameTexts(tool, cmd string, f checkHardBlocksCoreForms) []string {
	if posixShellTool(tool) && strings.Contains(cmd, "<<") {
		if rest, ok := heredocCutRest(cmd); ok {
			texts, _ := knownVarTexts(rest)
			return texts
		}
	}
	texts, _ := f.knownVars(cmd)
	return texts
}
