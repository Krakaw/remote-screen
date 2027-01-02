package desktop

import (
	"errors"

	"remote-screen/internal/viewer/platform"
)

// The login item launches the desktop app. It never captures the current
// command line, which may select a role or contain connection details.
type loginMode int

const (
	loginOff loginMode = iota
	loginOpen
	loginMinimized
)

// MinimizedArg is used by the desktop login items on Linux and Windows.
const MinimizedArg = "-start-minimized"

type loginItem interface {
	read() (loginMode, error)
	set(loginMode) error
}

// macOS uses its native Settings panel and SMAppService instead.
var systemLogin loginItem

type loginSettings struct {
	item    loginItem
	open    bool
	mode    loginMode
	readErr bool
	message string
}

var errLoginOccupied = errors.New("Another startup entry uses this name. Check your system’s startup settings.")
var errLoginPath = errors.New("Move Remote Screen to a shorter, simpler path and reopen it before enabling start at login.")
var errLoginMoved = errors.New("Login starts a different copy. Turn this setting off and back on to use this one.")

func (s *loginSettings) refresh() {
	mode, err := s.item.read()
	s.mode, s.readErr, s.message = mode, err != nil && !errors.Is(err, errLoginMoved), ""
	if err != nil {
		s.message = loginMessage(err)
	}
}

func loginMessage(err error) string {
	if errors.Is(err, errLoginOccupied) || errors.Is(err, errLoginPath) || errors.Is(err, errLoginMoved) {
		return err.Error()
	}
	return "Couldn’t access your login settings. Check permissions and try again."
}

func (a *app) canOpenSettings() bool {
	return (ShowSettings != nil || a.login.item != nil) && !a.installed && a.installing == nil &&
		(a.phase == choose || a.phase == setup || a.phase == sharing || a.phase == hosting)
}

// Settings is an overlay. The host, connection, approval timers and input
// receiver keep running, and Escape only dismisses the overlay.
func (a *app) handleSettings(e platform.Event, key string) bool {
	s := &a.login
	if s.open {
		switch {
		case e.Kind == "key" && (key == "escape" || key == "return" || key == "settings"),
			e.Kind == "click" && key == "doneSettings":
			s.open = false
			a.boxes = nil
		case e.Kind == "refresh":
			s.refresh()
		case e.Kind == "click" && !s.readErr && (key == "login" || key == "minimizeLogin"):
			mode := loginOff
			if key == "minimizeLogin" {
				if s.mode == loginOff {
					break
				}
				mode = loginOpen
				if s.mode == loginOpen {
					mode = loginMinimized
				}
			} else if s.mode == loginOff {
				mode = loginOpen
			}
			err := s.item.set(mode)
			s.refresh()
			if err != nil {
				s.message = loginMessage(err)
			} else if s.mode != mode {
				s.message = "The system didn’t save the change. Check your startup settings."
			}
		}
		return true
	}
	if key != "settings" || e.Kind != "click" && e.Kind != "key" || a.installing != nil || a.installed {
		return false
	}
	if ShowSettings != nil {
		ShowSettings()
		return true
	}
	if !a.canOpenSettings() {
		return false
	}
	s.refresh()
	s.open = true
	a.boxes = nil
	return true
}

func (p *painter) loginForm(x, y, w int) {
	s := p.login
	p.text(x, y+13, -25, ink, "Settings")
	p.text(x, y+55, -17, ink, "When you sign in")
	if !s.readErr {
		p.check("login", x, y+78, w, s.mode != loginOff, "Start Remote Screen at login")
		if s.mode != loginOff {
			p.check("minimizeLogin", x+27, y+116, w-27, s.mode == loginMinimized, "Start minimized")
		} else {
			p.box(x+27, y+116, 18, 18, 4, border)
			p.box(x+28, y+117, 16, 16, 3, paper)
			p.text(x+54, y+130, 14, muted, "Start minimized")
		}
	}
	if s.message != "" {
		p.messageText(x, y+178, w, s.message)
	} else {
		p.text(x, y+178, 15, muted, "Applies only to your account on this computer.")
		if p.canReceiveInput {
			p.text(x, y+209, 15, ink, "If paired, the viewer reconnects to your Mac.")
			p.text(x, y+232, 15, ink, "Otherwise, choose a role when the app opens.")
		} else {
			p.text(x, y+209, 15, ink, "Choose Host or Viewer when the app opens.")
		}
	}
	p.text(x, y+319, 14, muted, "Changes are saved automatically.")
}
