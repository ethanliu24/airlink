package node

import (
	"airlink/internal/logging"
	"errors"
	"fmt"
	"log/slog"
	"net"
)

var (
	ErrNodeClosed     = errors.New("node is closed")
	ErrNodeStarted    = errors.New("node is already started")
	ErrNodeNotStarted = errors.New("node has not started")
)

func (n *P2PNode) Start() error {
	n.discoveryOps.Lock()
	previousVisibility := n.pendingVisibility
	n.discoveryOps.Unlock()
	settings, settingsErr := n.settingsDocument.Read()

	n.discoveryOps.Lock()
	n.lifecycleMu.Lock()
	switch {
	case n.closing:
		n.lifecycleMu.Unlock()
		n.discoveryOps.Unlock()
		return ErrNodeClosed
	case n.started:
		n.lifecycleMu.Unlock()
		n.discoveryOps.Unlock()
		return ErrNodeStarted
	}

	var err error
	if settingsErr != nil {
		err = fmt.Errorf("read settings: %w", settingsErr)
	} else {
		n.appEventManager.StartListening()
		n.nodeEventManager.StartListening()

		err = n.listen()
		if err != nil {
			err = fmt.Errorf("start receiver: %w", err)
		} else {
			n.listening = true
		}
	}
	n.lifecycleMu.Unlock()

	if err == nil {
		visible := settings.VisibleOnNetwork
		if n.pendingVisibility != nil && n.pendingVisibility != previousVisibility {
			visible = *n.pendingVisibility
		}

		n.pendingVisibility = nil
		err = n.setAdvertising(visible)
	}

	n.lifecycleMu.Lock()
	if n.closing {
		n.lifecycleMu.Unlock()
		n.discoveryOps.Unlock()
		return ErrNodeClosed
	}

	if err != nil {
		n.closing = true
		n.lifecycleMu.Unlock()
		n.discoveryOps.Unlock()
		n.Cleanup()
		return err
	}

	n.started = true
	n.workers.Add(1)
	n.lifecycleMu.Unlock()
	n.discoveryOps.Unlock()

	defer n.workers.Done()
	n.logger.Info("Node started", "op", "start")

	return nil
}

func (n *P2PNode) Cleanup() {
	n.shutdownOnce.Do(func() {
		n.lifecycleMu.Lock()
		n.closing = true
		n.listening = false
		n.cancelRuntime()
		n.transferManager.CleanUp()
		if n.cancelPeerDiscovery != nil {
			n.cancelPeerDiscovery()
		}
		n.lifecycleMu.Unlock()

		n.sender.CleanUp()
		n.receiver.CleanUp()

		n.discoveryOps.Lock()
		discoveryErr := n.peerManager.Stop()
		n.discoveryOps.Unlock()

		n.workers.Wait()
		n.transferManager.Wait()
		n.nodeEventManager.CleanUp()
		n.appEventManager.CleanUp()

		transportErr := n.transport.Close()
		var socketErr error
		if n.transport.Conn.LocalAddr() != nil {
			socketErr = n.transport.Conn.Close()
		}

		failures := []struct {
			code string
			err  error
		}{
			{code: "discovery_stop_failed", err: discoveryErr},
			{code: "transport_close_failed", err: transportErr},
			{code: "socket_close_failed", err: socketErr},
		}

		for _, failure := range failures {
			if failure.err != nil && !errors.Is(failure.err, net.ErrClosed) {
				logging.Failure(n.logger, slog.LevelWarn, "Node cleanup failed", "cleanup", failure.code, failure.err)
			}
		}
	})
}
