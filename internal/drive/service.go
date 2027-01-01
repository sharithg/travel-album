package drive

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
)

// Service signs in to Google and keeps linked trips up to date.
type Service struct {
	cfg   Config
	store *album.Store
	blobs blob.Store

	// Timings, set before use; tests shorten them.
	Every   time.Duration // between automatic runs of a trip
	Tick    time.Duration // how often to look for due trips
	Lease   time.Duration // how long a silent run keeps its trip
	Backoff time.Duration // first wait before a retry
	Workers int           // photos copied at once, over all trips
	// BuildEvery is how often a long run puts what has arrived on the timeline.
	BuildEvery time.Duration

	owner              string // names this process's leases
	client, noRedirect *http.Client
	wake               chan struct{}
	slots              func() chan struct{}
	refreshing         sync.Mutex
	mu                 sync.Mutex
	token              cached
	running            map[string]bool
	runs               sync.WaitGroup
}

// New builds the service. It does nothing until Run.
func New(cfg Config, store *album.Store, blobs blob.Store) *Service {
	s := &Service{
		cfg: cfg, store: store, blobs: blobs,
		Every: 15 * time.Minute, Tick: 10 * time.Second, Lease: time.Minute, Backoff: time.Second, Workers: 3, BuildEvery: 20 * time.Second,
		owner: album.NewID(), wake: make(chan struct{}, 1), running: map[string]bool{},
	}
	s.slots = sync.OnceValue(func() chan struct{} { return make(chan struct{}, s.Workers) })
	s.client = &http.Client{
		Timeout: 2 * time.Minute,
		// The access token must not follow a redirect to another host.
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || !s.cfg.Endpoints.Trusted(r.URL) {
				return errors.New("redirect refused")
			}
			return nil
		},
	}
	s.noRedirect = &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return s
}

// Config returns the settings in use.
func (s *Service) Config() Config { return s.cfg }

// Available reports whether Drive is configured.
func (s *Service) Available() bool { return s.cfg.Unavailable == "" }

// Wake looks for due trips now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// SyncNow queues a trip.
func (s *Service) SyncNow(ctx context.Context, tripID string) error {
	if err := s.store.QueueDrive(ctx, tripID); err != nil {
		return err
	}
	s.Wake()
	return nil
}

// Run syncs linked trips until ctx ends, then waits for the runs to stop.
func (s *Service) Run(ctx context.Context) {
	if !s.Available() {
		return
	}
	tick := time.NewTicker(s.Tick)
	defer tick.Stop()
	defer s.runs.Wait()
	for {
		if err := s.startDue(ctx); err != nil && ctx.Err() == nil {
			log.Print("drive sync: ", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
	}
}

// maxRuns is how many trips are synced at once.
const maxRuns = 2

func (s *Service) startDue(ctx context.Context) error {
	a, err := s.store.DriveAccount(ctx)
	if errors.Is(err, album.ErrNotFound) || err == nil && a.Problem == album.ProblemReconnect {
		return nil
	} else if err != nil {
		return err
	}
	due, err := s.store.DueDrive(ctx, s.Every)
	if err != nil {
		return err
	}
	for _, id := range due {
		s.mu.Lock()
		free := !s.running[id] && len(s.running) < maxRuns
		if free {
			s.running[id] = true
		}
		s.mu.Unlock()
		if !free {
			continue
		}
		s.runs.Go(func() {
			err := s.SyncTrip(ctx, id)
			s.mu.Lock()
			delete(s.running, id)
			s.mu.Unlock()
			if err == nil {
				s.Wake() // another trip may be waiting for the place
			} else if ctx.Err() == nil && !errors.Is(err, album.ErrLeaseLost) {
				log.Printf("drive sync of %s: %v", id, err)
			}
		})
	}
	return nil
}

// note records on the account a failure that concerns every trip.
func (s *Service) note(ctx context.Context, token []byte, err error) {
	var off *APIDisabledError
	var problem, link string
	switch {
	case errors.Is(err, ErrReconnect):
		problem = album.ProblemReconnect
	case errors.As(err, &off):
		problem, link = album.ProblemAPIDisabled, off.URL
	default:
		return
	}
	if err := s.store.SetDriveProblem(context.WithoutCancel(ctx), token, problem, link); err != nil {
		log.Print("drive: ", err)
	}
}
