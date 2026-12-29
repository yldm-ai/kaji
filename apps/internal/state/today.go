package state

import "time"

// Today is the time, for texts that name a day by how long ago it was: what reads it is written again after midnight (tracked).
func (s *AppState) Today() time.Time {
	s.days.Get()
	return s.Scope.WallTime()
}

// watchDays looks once a minute whether another day has begun, as a timer set for midnight would be late by the time the device slept.
func (s *AppState) watchDays() {
	day := func() int { return s.Scope.WallTime().Local().YearDay() }
	last := day()
	var look func()
	look = func() {
		if now := day(); now != last {
			last = now
			s.days.Update(func(n int) int { return n + 1 })
		}
		s.Scope.AfterFunc(time.Minute, look)
	}
	s.Scope.AfterFunc(time.Minute, look)
}
