package node

import (
	"airlink/internal/logging"
	"log/slog"
)

func (n *P2PNode) Start() error {
	n.appEventManager.StartListening()
	n.nodeEventManager.StartListening()

	err := n.listen()
	if err != nil {
		return err
	}

	err = n.GoOnline()
	if err != nil {
		n.receiver.CleanUp()
		return err
	}

	n.logger.Info("Node started", "op", "start")
	return nil
}

func (n *P2PNode) Cleanup() {
	discoveryErr := n.peerManager.Stop()

	n.nodeEventManager.CleanUp()
	n.appEventManager.CleanUp()
	n.transferManager.CleanUp()
	n.receiver.CleanUp()
	n.sender.CleanUp()

	transportErr := n.transport.Close()

	failures := []struct {
		code string
		err  error
	}{
		{code: "discovery_stop_failed", err: discoveryErr},
		{code: "transport_close_failed", err: transportErr},
	}

	for _, failure := range failures {
		if failure.err != nil {
			logging.Failure(n.logger, slog.LevelWarn, "Node cleanup failed", "cleanup", failure.code, failure.err)
		}
	}
}
