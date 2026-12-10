package config

import (
	"sync"
	"sync/atomic"
)

// Store holds the active config, which can be re-read while running.
type Store struct {
	path   string
	check  func(*Config) error
	reload sync.Mutex // an older read must not overwrite a newer one
	active atomic.Pointer[Config]
}

// NewStore starts with cfg, which was loaded from path. check can reject a
// reloaded config.
func NewStore(path string, cfg *Config, check func(*Config) error) *Store {
	s := &Store{path: path, check: check}
	s.active.Store(cfg)
	return s
}

func (s *Store) Current() *Config { return s.active.Load() }

// Reload re-reads the file. On error the active config stays as it was.
func (s *Store) Reload() (*Config, error) {
	s.reload.Lock()
	defer s.reload.Unlock()
	cfg, err := Load(s.path)
	if err != nil {
		return nil, err
	}
	if err := s.check(cfg); err != nil {
		return nil, err
	}
	s.active.Store(cfg)
	return cfg, nil
}
