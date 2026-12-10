package events

import (
	"go.rockorager.dev/vaxis"
)

type EventClickSetEvent interface {
	SetEvent(vaxis.Mouse)
}

type EventClick struct {
	Event  vaxis.Mouse
	NetID  string
	Buffer string
}

func (e *EventClick) SetEvent(ev vaxis.Mouse) {
	e.Event = ev
}

type EventClickNick struct {
	EventClick
	Nick string
}

type EventClickLink struct {
	EventClick
	Link  string
	Mouse bool
}

type EventClickChannel struct {
	EventClick
	Channel string
}

type EventFileUpload struct {
	Progress float64
	Location string
	Error    string
}

type EventOpenLink struct {
	Link string
}

type TypoRange struct {
	Start int
	End   int
}

type EventSpellCheck struct {
	Typos []TypoRange
}
