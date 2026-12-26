package app

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/adb"
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/serial"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// serialPorts lists the serial ports of this computer; a variable so that
// tests can stand in.
var serialPorts = serial.Ports

// adbDevices lists the devices of this computer's adb server; a variable
// so that tests can stand in.
var adbDevices = adb.Devices

// stopBitChoices are the stop-bit settings, as the editor offers them.
var stopBitChoices = []serial.StopBits{serial.Stop1, serial.Stop1Half, serial.Stop2}

// streamForm is the editor's fields for Telnet, serial and ADB hosts.
type streamForm struct {
	// proto is the protocol's index in protocols.
	proto int
	// device and the settings are a serial host's line; dataBits is the
	// index of 5..8, stopBits of stopBitChoices. baudText is the baud
	// field's text, baud what it reads as (badBaud when it reads as no
	// rate).
	device             string
	baudText           string
	baud               int
	dataBits, stopBits int
	parity             serial.Parity
	// ports are the serial ports found, portsRead once they were looked
	// for; portPick is the ports select.
	ports     []string
	portsRead bool
	portPick  string
	// newLine is the index of newLineChoices, backspace of
	// backspaceChoices.
	newLine   int
	backspace int
	localEcho bool
	// adb are the Android devices found for an ADB host.
	adb adbList
}

// adbList is the Android devices the adb server has, as the editor
// offers them: read once looked for, busy while it is, err when it
// could not be.
type adbList struct {
	devices []adb.Device
	read    bool
	busy    bool
	err     error
	pick    string
}

// protocol is the protocol chosen.
func (f *hostForm) protocol() assets.Protocol {
	if f.proto < 0 || f.proto >= len(protocols) {
		return assets.ProtoSSH
	}
	return protocols[f.proto]
}

// loadStream fills the stream fields from h, or the defaults of a new
// host for nil.
func (f *hostForm) loadStream(h *assets.Host) {
	f.baud, f.dataBits = serial.DefaultBaud, 3
	defer func() { f.baudText = strconv.Itoa(f.baud) }()
	if h == nil {
		return
	}
	f.proto = max(0, slices.Index(protocols, h.Protocol))
	f.newLine = max(0, slices.Index(newLineChoices, h.NewLine))
	f.backspace = max(0, slices.Index(backspaceChoices, h.Backspace))
	f.localEcho = h.LocalEcho
	if h.Serial != nil {
		sc := h.Serial.Config().Normalized()
		f.device, f.baud, f.parity = sc.Device, sc.Baud, sc.Parity
		f.dataBits = min(3, max(0, sc.DataBits-5))
		f.stopBits = max(0, slices.Index(stopBitChoices, sc.StopBits))
	}
}

// badBaud is the rate a baud field that reads as none gives: Validate
// rejects it, so the host is not saved.
const badBaud = -1

// baudOf is the rate typed in a baud field, badBaud for none.
func baudOf(text string) int {
	b, err := serial.ParseBaud(text)
	if err != nil {
		return badBaud
	}
	return b
}

// applyStream puts the stream fields into h.
func (f *hostForm) applyStream(h *assets.Host) {
	h.Protocol = f.protocol()
	h.NewLine, h.LocalEcho = newLineChoices[min(max(0, f.newLine), len(newLineChoices)-1)], f.localEcho
	h.Backspace = backspaceChoices[min(max(0, f.backspace), len(backspaceChoices)-1)]
	h.Serial = nil
	if h.Protocol == assets.ProtoSerial {
		h.Serial = &assets.SerialLine{Device: strings.TrimSpace(f.device), Baud: f.baud, DataBits: 5 + f.dataBits,
			Parity: string(f.parity), StopBits: string(stopBitChoices[min(max(0, f.stopBits), len(stopBitChoices)-1)])}
	}
}

// setProtocol switches the editor from protocol index prev to f.proto:
// a login the new protocol has not falls back to its first, and a default
// port follows.
func (a *App) setProtocol(m locales.Messages, f *hostForm, prev int) {
	old := assets.ProtoSSH
	if prev >= 0 && prev < len(protocols) {
		old = protocols[prev]
	}
	p := f.protocol()
	if f.auth == "" {
		f.auth = a.authLabel(m, f.orig)
	}
	choices := a.protoAuthChoices(m, p)
	if !slices.ContainsFunc(choices, func(ch authChoice) bool { return ch.label == f.auth }) {
		f.auth = choices[0].label
		if p == assets.ProtoSSH {
			f.auth = a.askLabel(m)
		}
	}
	if port := strings.TrimSpace(f.port); p.DefaultPort() != 0 && (port == "" || port == strconv.Itoa(old.DefaultPort())) {
		f.port = strconv.Itoa(p.DefaultPort())
	}
	if p == assets.ProtoSerial && !f.portsRead {
		f.readPorts()
	}
}

// readADBDevices asks the adb server for its devices, off the UI thread,
// starting it if need be, and picks the first ready one for a host that
// has no device yet.
func (a *App) readADBDevices(f *hostForm) {
	if f.adb.busy {
		return
	}
	f.adb.read, f.adb.busy = true, true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list, err := adbDevices(ctx)
		a.post(func() {
			f.adb.devices, f.adb.err, f.adb.busy = list, err, false
			if strings.TrimSpace(f.address) != "" {
				return
			}
			for _, d := range list {
				if d.Ready() {
					f.address = d.Serial
					return
				}
			}
		})
	}()
}

// readPorts looks for the serial ports, and picks the first for a host
// that has none yet.
func (f *hostForm) readPorts() {
	f.ports, _ = serialPorts()
	f.portsRead = true
	if strings.TrimSpace(f.device) == "" && len(f.ports) > 0 {
		f.device = f.ports[0]
	}
}

// protocolField is the editor's protocol switch.
func (a *App) protocolField(m locales.Messages, f *hostForm) {
	sideField(m.FieldProtocol(), func() {
		var prev int
		linked(&prev, func() int { return f.proto })
		formSegmented(&f.proto, false, m.ProtocolSSH(), m.ProtocolTelnet(), m.ProtocolSerial(), m.ProtocolRdp(), m.ProtocolAdb()).Label(m.FieldProtocol()).OnChange(func() {
			a.setProtocol(m, f, prev)
		})
	})
}

// serialFields are a serial host's port and line settings.
func (a *App) serialFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	when(func() bool { return !f.portsRead }, func() {
		f.readPorts()
	})
	sideField(m.FieldDevice(), func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				formTextInput(&f.device).Placeholder(val(devicePlaceholder)).Label(m.FieldDevice()).Style(style.Grow(1), style.Shrink(1))
				IconButton{Icon: icons.Refresh, Label: m.RefreshPorts()}.Show(func() {
					f.readPorts()
				})
			})
			show(func() bool { return len(f.ports) == 0 }, func() {
				ui.Text(m.NoSerialPorts()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			}, func() {
				linked(&f.portPick, func() string {
					if port := strings.TrimSpace(f.device); slices.Contains(f.ports, port) {
						return port
					}
					return m.FieldDevice()
				})
				all := func() []string { return append([]string{m.FieldDevice()}, f.ports...) }
				formSelect(&f.portPick, all()).Label(m.FieldDevice()).Style(style.Width(style.Fill)).OnChange(func() {
					if f.portPick != m.FieldDevice() {
						f.device = f.portPick
					}
				})
			})
		})
	})
	sideField(m.FieldBaud(), func() {
		bauds := make([]string, 0, len(serial.Bauds))
		for _, b := range serial.Bauds {
			bauds = append(bauds, strconv.Itoa(b))
		}
		linked(&f.baud, func() int { return baudOf(f.baudText) })
		bad := func() bool { return f.baud == badBaud }
		ui.Column().Style(style.Gap(theme.Space(1))).Children(func() {
			in := formComboInput(&f.baudText, func() []string { return bauds }).Label(m.FieldBaud()).Style(style.Width(140)).Invalid(val(bad))
			in.Style(style.Dynamic(val(func() style.Attr {
				if bad() {
					return style.Of(style.BorderWidth(1), style.BorderColor(tok.Danger))
				}
				return style.Of()
			})))
			show(bad, func() {
				ui.Text(m.BaudInvalid(strconv.Itoa(serial.MaxBaud))).Style(style.FontSize(theme.Caption), style.TextColor(tok.Danger), style.Width(220))
			})
		})
	})
	sideField(m.FieldDataBits(), func() {
		formSegmented(&f.dataBits, false, "5", "6", "7", "8").Label(m.FieldDataBits())
	})
	sideField(m.FieldParity(), func() {
		labels, codes := parityChoices(m)
		var lbl string
		linked(&lbl, func() string {
			lbl := labels[max(0, slices.Index(codes, f.parity))]
			return lbl
		})
		formSelect(&lbl, labels).Label(m.FieldParity()).Style(style.Width(140)).OnChange(func() {
			f.parity = codes[max(0, slices.Index(labels, lbl))]
		})
	})
	sideField(m.FieldStopBits(), func() {
		formSegmented(&f.stopBits, false, "1", "1.5", "2").Label(m.FieldStopBits())
	})
}

// adbFields are an ADB host's device: typed, or picked from those the
// adb server has.
func (a *App) adbFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	when(func() bool { return !f.adb.read }, func() {
		a.readADBDevices(f)
	})
	sideField(m.FieldAdbDevice(), func() {
		ui.Column().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				formTextInput(&f.address).Placeholder("192.168.1.20:5555").Label(m.FieldAdbDevice()).Style(style.Grow(1), style.Shrink(1))
				liveIconButton(func() IconButton {
					return IconButton{Icon: icons.Refresh, Label: m.RefreshAdbDevices(), Disabled: f.adb.busy}
				}, func() {
					a.readADBDevices(f)
				})
			})
			muted := func(s string) {
				ui.Text(s).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
			}
			anew(func() int {
				switch {
				case f.adb.busy:
					return 1
				case f.adb.err != nil:
					return 2
				case len(f.adb.devices) == 0:
					return 3
				default:
					return 4
				}
			}, func(v int) {
				switch v {
				case 1: // f.adb.busy
					muted(m.AdbSearching())
				case 2: // f.adb.err != nil
					anew(func() string { return adbListErrText(m, f.adb.err) }, func(v string) {
						muted(v)
					})
				case 3: // len(f.adb.devices) == 0
					muted(m.NoAdbDevices())
				case 4: // the devices found
					anewValue(func() []adb.Device { return f.adb.devices }, func(devices []adb.Device) {
						labels := []string{m.FieldAdbDevice()}
						for _, d := range devices {
							labels = append(labels, adbDeviceLabel(m, d))
						}
						linked(&f.adb.pick, func() string {
							i := slices.IndexFunc(devices, func(d adb.Device) bool { return d.Serial == strings.TrimSpace(f.address) })
							return labels[i+1]
						})
						formSelect(&f.adb.pick, labels).Label(m.FieldAdbDevice()).Style(style.Width(style.Fill)).OnChange(func() {
							if i := slices.Index(labels, f.adb.pick); i > 0 {
								f.address = devices[i-1].Serial
							}
						})
					})
				}
			})
			muted(m.AdbDeviceHint())
		})
	})
}

// adbDeviceLabel names a device in the editor's list: its serial number,
// its model and, when no shell can open on it, why.
func adbDeviceLabel(m locales.Messages, d adb.Device) string {
	s := d.Serial
	if d.Model != "" {
		s += " · " + d.Model
	}
	switch {
	case d.Ready():
	case d.State == "unauthorized" || d.State == "authorizing":
		s += " (" + m.AdbStateUnauthorized() + ")"
	default:
		s += " (" + m.AdbStateUnavailable() + ")"
	}
	return s
}

// adbListErrText explains a device list that could not be read.
func adbListErrText(m locales.Messages, err error) string {
	if errors.Is(err, adb.ErrNoADB) {
		return m.ErrAdbMissing()
	}
	return m.ErrAdbServer()
}

// streamTermFields are what Return and Backspace send and the local echo
// of a Telnet or serial host.
func (a *App) streamTermFields(m locales.Messages, tok theme.Tokens, f *hostForm) {
	sideField(m.FieldNewLine(), func() {
		formSegmented(&f.newLine, false, newLineLabels...).Label(m.FieldNewLine())
	})
	sideField(m.FieldBackspace(), func() {
		formSegmented(&f.backspace, false, backspaceLabels...).Label(m.FieldBackspace())
	})
	sideField("", func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			formCheckbox(&f.localEcho, m.LocalEcho())
			ui.Text(m.LocalEchoHint()).Style(style.FontSize(theme.Caption), style.TextColor(tok.TextMuted))
		})
	})
}

// devicePlaceholder is how a serial port is named on this system.
func devicePlaceholder() string {
	switch runtime.GOOS {
	case "windows":
		return "COM3"
	case "darwin":
		return "/dev/cu.usbserial-0001"
	}
	return "/dev/ttyUSB0"
}
