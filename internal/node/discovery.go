package node

import (
	"airlink/internal/discovery"
	"airlink/internal/logging"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

func (n *P2PNode) GoOnline() error {
	n.discoveryOps.Lock()
	defer n.discoveryOps.Unlock()

	n.lifecycleMu.Lock()
	closing := n.closing
	n.lifecycleMu.Unlock()

	if closing {
		return ErrNodeClosed
	}

	return n.setAdvertising(true)
}

func (n *P2PNode) GoOffline() error {
	n.discoveryOps.Lock()
	defer n.discoveryOps.Unlock()

	n.lifecycleMu.Lock()
	closing := n.closing
	n.lifecycleMu.Unlock()

	if closing {
		return ErrNodeClosed
	}

	return n.setAdvertising(false)
}

// setAdvertising must be called with discoveryOps held.
func (n *P2PNode) setAdvertising(visible bool) error {
	if visible {
		if err := n.peerManager.Start(); err != nil && !errors.Is(err, discovery.ErrPeerManagerStarted) {
			return fmt.Errorf("start discovery: %w", err)
		}
	} else if err := n.peerManager.Stop(); err != nil {
		return fmt.Errorf("stop discovery: %w", err)
	}

	return nil
}

func (n *P2PNode) applySettingsVisibility(visible bool) error {
	n.discoveryOps.Lock()
	defer n.discoveryOps.Unlock()

	n.lifecycleMu.Lock()
	started, closing := n.started, n.closing
	n.lifecycleMu.Unlock()

	if closing {
		return nil
	}

	if !started {
		n.pendingVisibility = &visible
		return nil
	}
	
	return n.setAdvertising(visible)
}

func (n *P2PNode) GetPeers() []discovery.PeerRecord {
	return n.peerManager.GetPeers()
}

func (n *P2PNode) StartPeerDiscovery(pollingFrequency time.Duration) {
	n.lifecycleMu.Lock()
	defer n.lifecycleMu.Unlock()

	if n.closing || pollingFrequency <= 0 {
		return
	}

	if n.cancelPeerDiscovery != nil {
		n.cancelPeerDiscovery()
	}

	previous := n.discoveryDone
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	n.cancelPeerDiscovery = cancel
	n.discoveryDone = done
	n.workers.Add(1)

	go func() {
		defer n.workers.Done()
		defer close(done)

		if previous != nil {
			<-previous
		}

		n.pollPeers(ctx, pollingFrequency)
	}()
}

func (n *P2PNode) pollPeers(ctx context.Context, interval time.Duration) {
	logger := n.discoveryLogger
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	failing := false
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, err := n.peerManager.Discover(ctx)
			if ctx.Err() != nil {
				return
			}

			switch {
			case err != nil && !failing:
				logging.Failure(logger, slog.LevelWarn, "Peer discovery failed",
					"poll", "discovery_poll_failed", err)
			case err == nil && failing:
				logger.Info("Peer discovery recovered", "op", "poll")
			}

			failing = err != nil
		}
	}
}

func (n *P2PNode) StopPeerDiscovery() {
	n.lifecycleMu.Lock()
	done := n.discoveryDone
	if n.cancelPeerDiscovery != nil {
		n.cancelPeerDiscovery()
		n.cancelPeerDiscovery = nil
	}
	n.lifecycleMu.Unlock()

	if done != nil {
		<-done
	}
}
