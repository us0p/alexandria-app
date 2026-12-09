package web

import (
	"time"

	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
)

func rewriteOriginFixture() *projection.RewriteOrigin {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	o := &projection.RewriteOrigin{Reasons: []projection.RewriteReason{
		{Reason: questions.ReasonAmbiguous, Comment: "duas leituras", At: at},
		{Disputed: true, Comment: "a nota aceita", At: at},
	}}
	o.Previous.Prompt = "Antes?"
	return o
}
