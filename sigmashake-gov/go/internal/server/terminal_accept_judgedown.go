package server

import "log"

var acceptJudgeNotify func(down bool, detail string)

func acceptJudgeDown(detail string) {
	log.Printf("[accept] judge down: 5 judge errors in a row; the engine types no key until a verdict succeeds: %s", detail)
	if acceptJudgeNotify != nil {
		acceptJudgeNotify(true, detail)
	}
}

func acceptJudgeUp() {
	log.Printf("[accept] judge up: a verdict succeeded after an outage")
	if acceptJudgeNotify != nil {
		acceptJudgeNotify(false, "")
	}
}
