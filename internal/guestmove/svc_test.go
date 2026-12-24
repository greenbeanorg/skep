package guestmove

// tryNew is New.
func tryNew(o Options) (*Service, error) { return New(o) }

// newSvc is New with every check given.
func newSvc(o Options) *Service {
	s, err := tryNew(o)
	if err != nil {
		panic(err)
	}
	return s
}
