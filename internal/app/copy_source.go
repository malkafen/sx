package app

import (
	"errors"
	"io"
)

// Only EOF at the declared size lets MultiReader send the commit line.
type uploadSource struct {
	data io.LimitedReader
	err  error
}

func (s *uploadSource) Read(p []byte) (int, error) {
	if s.data.N == 0 {
		var extra [1]byte
		n, err := s.data.R.Read(extra[:])
		if n != 0 || err == nil {
			err = errors.New("upload source exceeds reported size")
		}
		if err != io.EOF {
			s.err = err
		}
		return 0, err
	}
	n, err := s.data.Read(p)
	if err == io.EOF && s.data.N != 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}
