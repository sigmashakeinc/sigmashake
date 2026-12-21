package chatbridge

type AnswerWriter interface {
	WriteAnswer(sessionID, text string) error
}

func (r *Router) writeAnswer(sessionID, text string) error {
	if aw, ok := r.sp.(AnswerWriter); ok {
		return aw.WriteAnswer(sessionID, text)
	}
	return r.sp.Write(sessionID, text)
}
