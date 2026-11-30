package snmp

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
)

// TrapSender is the snmp_trap notification channel: it sends the
// SEMITRONICA-DC-EMS-MIB notifications to a management system.
type TrapSender struct {
	ch     *config.SNMPTrapChannel
	root   *config.Config
	engine *Engine
	host   string
	port   uint16
}

// NewTrapSender returns the sender of a channel. The notifications come
// from engine, the agent's: an SNMPv3 notification is sent by its
// authoritative engine, and the boot counter that LoadEngine keeps lets a
// manager accept them again after a restart.
func NewTrapSender(ch *config.SNMPTrapChannel, root *config.Config, engine *Engine) (*TrapSender, error) {
	if engine == nil {
		return nil, fmt.Errorf("snmp_trap target %q: no SNMP engine", ch.Target)
	}
	host, port := ch.Target, "162"
	if h, p, err := net.SplitHostPort(ch.Target); err == nil {
		host, port = h, p
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("snmp_trap target %q: bad port", ch.Target)
	}
	return &TrapSender{ch: ch, root: root, engine: engine, host: host, port: uint16(n)}, nil
}

// Send implements notification.Sender.
func (s *TrapSender) Send(ctx context.Context, m *notification.Message) (string, error) {
	g := &gosnmp.GoSNMP{Target: s.host, Port: s.port, Transport: "udp", Timeout: 5 * time.Second, Retries: 0,
		Context: ctx, Logger: gosnmp.NewLogger(quietLogger())}
	switch s.ch.Version {
	case "v1", "v2c":
		// v1 managers get v2c notifications; v1 trap PDUs cannot carry
		// the notification OIDs of an SMIv2 MIB without translation.
		g.Version, g.Community = gosnmp.Version2c, s.root.Secret(s.ch.CommunitySecret)
	case "v3":
		g.Version, g.SecurityModel, g.MsgFlags = gosnmp.Version3, gosnmp.UserSecurityModel, msgFlags(s.ch.User)
		sp := usm(s.ch.User, s.root, g.Logger)
		// Traps are sent by the authoritative engine: this one.
		sp.AuthoritativeEngineID = s.engine.ID
		sp.AuthoritativeEngineBoots, sp.AuthoritativeEngineTime = s.engine.Boots, s.engine.Time()
		g.SecurityParameters = sp
	}
	if err := g.Connect(); err != nil {
		return "", err
	}
	defer g.Conn.Close()
	trapOID := OIDTrapTest
	var vars []gosnmp.SnmpPDU
	if a := m.Alarm; a != nil {
		switch m.Event {
		case notification.EventRaise:
			trapOID = OIDTrapAlarmRaised
		case notification.EventClear:
			trapOID = OIDTrapAlarmCleared
		case notification.EventAck:
			trapOID = OIDTrapAlarmAcknowledged
		default:
			trapOID = OIDTrapAlarmActive
		}
		idx := uint32(max(a.ID, 0)) //nolint:gosec
		col := func(c uint32) string { return OIDDcEmsAlarmEntry.Append(c, idx).Dotted() }
		sev := 1
		if a.Severity == alarm.Critical {
			sev = 2
		}
		vars = []gosnmp.SnmpPDU{
			{Name: col(2), Type: gosnmp.OctetString, Value: a.Key},
			{Name: col(3), Type: gosnmp.OctetString, Value: a.Name},
			{Name: col(4), Type: gosnmp.Integer, Value: sev},
			{Name: col(6), Type: gosnmp.OctetString, Value: a.Message},
			{Name: col(7), Type: gosnmp.OctetString, Value: string(a.Point)},
		}
	} else {
		vars = []gosnmp.SnmpPDU{{Name: OIDDcEmsSite.Append(1, 0).Dotted(), Type: gosnmp.OctetString, Value: m.Site.ID}}
	}
	pdus := append([]gosnmp.SnmpPDU{
		{Name: OIDSysUpTime.Dotted(), Type: gosnmp.TimeTicks, Value: s.engine.Ticks()},
		{Name: OIDSnmpTrapOID.Dotted(), Type: gosnmp.ObjectIdentifier, Value: trapOID.Dotted()},
	}, vars...)
	if _, err := g.SendTrap(gosnmp.SnmpTrap{Variables: pdus}); err != nil {
		return "", err
	}
	return s.ch.Target, nil
}
