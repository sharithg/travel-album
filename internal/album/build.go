package album

import (
	"context"
	"errors"
)

var errNothingToBuild = errors.New("nothing to build")

// BuildTimeline puts a trip's waiting dated photos onto its timeline, and saves
// nothing if there are none. With onlyStarted, a trip without moments is left
// for its owner to check first.
func (s *Store) BuildTimeline(ctx context.Context, tripID string, onlyStarted bool) error {
	err := s.Update(ctx, tripID, func(t *Trip) error {
		if onlyStarted && len(t.Moments) == 0 || t.Build() == 0 {
			return errNothingToBuild
		}
		return nil
	})
	if errors.Is(err, errNothingToBuild) {
		return nil
	}
	return err
}
