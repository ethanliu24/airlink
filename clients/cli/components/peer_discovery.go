package components

import (
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	peerTableColumnPadding        = 2
	peerTableCompactColumnPadding = 1
	peerTableMinPaddedWidth       = 44
	peerTableRowPadding           = 0
	peerTableFooterGap            = 1
	peerTableMinFooterGapHeight   = 8
	peerTableMinFullFooterHeight  = 4
)

type DiscoveredPeerSelectedMsg struct {
	Picker   *PeerDiscovery
	PeerID   metadata.PeerId
	PeerAddr string
}

type PeerDiscovery struct {
	table    table.Model
	peers    []discovery.Peer
	peerID   metadata.PeerId
	peerAddr string
}

func NewPeerDiscovery(peerID metadata.PeerId, peerAddr string) *PeerDiscovery {
	return &PeerDiscovery{
		table:    table.New(table.WithFocused(true)),
		peerID:   peerID,
		peerAddr: peerAddr,
	}
}

// SetPeers refreshes the rows and preserves selection by peer ID.
func (p *PeerDiscovery) SetPeers(records []discovery.PeerRecord) {
	var selected metadata.PeerId
	if index := p.table.Cursor(); index >= 0 && index < len(p.peers) {
		selected = p.peers[index].Id
	}

	peers := make([]discovery.Peer, 0, len(records))
	for _, record := range records {
		peer := record.Peer
		if peer.Id == "" || peer.Address == nil {
			continue
		}
		if (p.peerID != "" && p.peerID != peer.Id) || (p.peerAddr != "" && p.peerAddr != peer.Address.String()) {
			continue
		}
		peers = append(peers, peer)
	}

	sort.Slice(peers, func(i, j int) bool {
		first, second := strings.ToLower(peers[i].Name), strings.ToLower(peers[j].Name)
		if first == second {
			return peers[i].Id < peers[j].Id
		}
		return first < second
	})

	rows := make([]table.Row, 0, len(peers))
	index := 0
	for i, peer := range peers {
		rows = append(
			rows,
			table.Row{
				SafeTerminalText(peer.Name),
				SafeTerminalText(peer.Address.String()),
				SafeTerminalText(peer.Id),
			},
		)

		if peer.Id == selected {
			index = i
		}
	}
	p.peers = peers
	p.table.SetRows(rows)
	if len(peers) != 0 {
		p.table.SetCursor(index)
	}
}

func (p *PeerDiscovery) Update(msg tea.KeyPressMsg) tea.Cmd {
	if len(p.peers) == 0 {
		return nil
	}
	if msg.Keystroke() == "enter" {
		peer := p.peers[p.table.Cursor()]
		return func() tea.Msg {
			return DiscoveredPeerSelectedMsg{Picker: p, PeerID: peer.Id, PeerAddr: peer.Address.String()}
		}
	}
	p.table, _ = p.table.Update(msg)
	return nil
}

func (p *PeerDiscovery) View(width, height int, extraHelp ...key.Binding) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	status := fmt.Sprintf("%d peers detected • Scanning...", len(p.peers))
	if len(p.peers) == 1 {
		status = "1 peer detected • Scanning..."
	}
	if len(p.peers) == 0 {
		status = "No matching peers yet • Scanning..."
	}
	if height == 1 {
		return ansi.Truncate(status, width, "...")
	}

	deviceWidth, addressWidth, idWidth := len("DEVICE"), len("ADDRESS"), len("PEER ID")
	for _, peer := range p.peers {
		deviceWidth = max(deviceWidth, ansi.StringWidth(SafeTerminalText(peer.Name)))
		addressWidth = max(addressWidth, ansi.StringWidth(SafeTerminalText(peer.Address.String())))
		idWidth = max(idWidth, ansi.StringWidth(SafeTerminalText(peer.Id)))
	}

	// Use compact padding when it allows all three columns to fit.
	columnPadding := peerTableColumnPadding
	contentWidth := deviceWidth + addressWidth + idWidth
	if width < peerTableMinPaddedWidth ||
		(contentWidth+6*peerTableColumnPadding > width && contentWidth+6*peerTableCompactColumnPadding <= width) {
		columnPadding = peerTableCompactColumnPadding
	}
	available := max(0, width-6*columnPadding)
	addressWidth = min(addressWidth, max(0, available-len("DEVICE")-len("PEER ID")))
	remaining := available - addressWidth
	// Reserve the full peer ID when the address and device header also fit.
	if remaining >= len("DEVICE")+idWidth {
		deviceWidth = remaining - idWidth
	} else {
		deviceWidth = min(deviceWidth, max(0, remaining-len("PEER ID")))
		idWidth = remaining - deviceWidth
	}

	cols := []table.Column{
		{Title: "DEVICE", Width: deviceWidth},
		{Title: "ADDRESS", Width: addressWidth},
		{Title: "PEER ID", Width: idWidth},
	}
	footerHeight := 1
	if height >= peerTableMinFullFooterHeight {
		footerHeight = 2
	}
	footerGap := 0
	if height >= peerTableMinFooterGapHeight {
		footerGap = min(peerTableFooterGap, height-footerHeight-1)
	}
	tableHeight := height - footerHeight - footerGap
	styles := table.DefaultStyles()
	styles.Selected = lipgloss.NewStyle().Bold(true).Reverse(true)
	styles.Header = styles.Header.Padding(0, columnPadding)
	styles.Cell = styles.Cell.Padding(0, columnPadding)
	headerHeight := 1
	if tableHeight >= 3 {
		styles.Header = styles.Header.BorderStyle(lipgloss.NormalBorder()).BorderBottom(true)
		headerHeight++
	}
	bodyHeight := max(0, tableHeight-headerHeight)
	rowHeight := 1
	if bodyHeight >= 2*(1+peerTableRowPadding) {
		styles.Cell = styles.Cell.Padding(0, columnPadding, peerTableRowPadding, columnPadding)
		rowHeight += peerTableRowPadding
	}

	// Render only the rows that fit. Bubbles scrolls in single-line increments,
	// so select the viewport explicitly when rows have vertical padding.
	rows := p.table.Rows()
	visibleRows := bodyHeight / rowHeight
	start := max(0, min(p.table.Cursor()-visibleRows+1, len(rows)-visibleRows))
	end := min(len(rows), start+visibleRows)
	tableView := table.New(
		table.WithStyles(styles), table.WithColumns(cols),
		table.WithRows(rows[start:end]), table.WithWidth(width), table.WithHeight(tableHeight),
	)
	if end > start {
		tableView.SetCursor(p.table.Cursor() - start)
	}

	lines := strings.Split(tableView.View(), "\n")
	if len(lines) > tableHeight {
		lines = lines[:tableHeight]
	}
	for len(lines) < tableHeight {
		lines = append(lines, "")
	}
	for range footerGap {
		lines = append(lines, "")
	}
	lines = append(lines, status)
	if footerHeight == 2 {
		selectHelp := "select"
		if len(extraHelp) > 1 {
			selectHelp = "pick"
		}
		bindings := []key.Binding{
			key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑↓", selectHelp)),
			key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
		}
		bindings = append(bindings, extraHelp...)
		bindings = append(bindings, key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "command")))
		lines = append(lines, ViewHelp(width, bindings...))
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "...")
	}
	return strings.Join(lines[:min(height, len(lines))], "\n")
}
