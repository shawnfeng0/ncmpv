// Package mpris exposes an MPRIS2 D-Bus interface so desktop environments
// (KDE Plasma, GNOME, playerctl, media keys) can display metadata and control
// playback.
package mpris

import (
	"fmt"
	"math"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/shawnfeng0/ncmpv/internal/model"
)

const (
	objectPath  = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	ifaceRoot   = "org.mpris.MediaPlayer2"
	ifacePlayer = "org.mpris.MediaPlayer2.Player"
)

// Handler receives playback control actions triggered by D-Bus clients.
type Handler interface {
	Play() error
	Pause() error
	Toggle() error
	Next() error
	Prev() error
	Stop() error
	SeekRelative(seconds float64) error
	SeekAbsolute(seconds float64) error
	SetVolume(level int) error
	SetShuffle(on bool) error
	SetRepeat(mode string) error
	Quit()
}

// Controller publishes MPRIS2 objects on the session D-Bus.
type Controller struct {
	conn    *dbus.Conn
	name    string
	props   *prop.Properties
	handler Handler

	mu          sync.Mutex
	lastStatus  string
	lastTrackID int64
	lastLength  int64
	lastVolume  float64
	lastShuffle bool
	lastLoop    string
}

// New registers the MPRIS2 D-Bus service. Returns an error if the session bus
// is unavailable (for example in headless environments).
func New(handler Handler) (*Controller, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}

	name := fmt.Sprintf("org.mpris.MediaPlayer2.ncmpv.instance%d", os.Getpid())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue|dbus.NameFlagReplaceExisting)
	if err != nil || (reply != dbus.RequestNameReplyPrimaryOwner && reply != dbus.RequestNameReplyAlreadyOwner) {
		_ = conn.Close()
		return nil, fmt.Errorf("request dbus name %s failed: %v (reply=%v)", name, err, reply)
	}

	c := &Controller{
		conn:       conn,
		name:       name,
		handler:    handler,
		lastStatus: "Stopped",
		lastVolume: 0.8,
		lastLoop:   "None",
	}
	if err := c.export(); err != nil {
		_, _ = conn.ReleaseName(name)
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// Close releases the D-Bus name and closes the connection.
func (c *Controller) Close() {
	if c == nil || c.conn == nil {
		return
	}
	_, _ = c.conn.ReleaseName(c.name)
	_ = c.conn.Close()
}

// UpdateState synchronizes playback status, metadata and position to D-Bus.
func (c *Controller) UpdateState(st model.Status) {
	if c == nil || c.props == nil {
		return
	}

	statusStr := "Stopped"
	if st.Playing {
		if st.Paused {
			statusStr = "Paused"
		} else {
			statusStr = "Playing"
		}
	}

	var trackID int64
	var lengthUs int64
	if st.Current != nil {
		trackID = st.Current.ID
		if st.Duration > 0 {
			lengthUs = int64(st.Duration * 1e6)
		} else if st.Current.Duration > 0 {
			lengthUs = int64(st.Current.Duration) * 1000
		}
	}
	vol := math.Round(float64(st.Volume)) / 100.0
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}
	loopStr := repeatToLoop(st.Repeat)
	posUs := int64(st.Position * 1e6)
	if posUs < 0 {
		posUs = 0
	}

	c.mu.Lock()
	statusChanged := statusStr != c.lastStatus
	metaChanged := trackID != c.lastTrackID || lengthUs != c.lastLength
	volChanged := math.Abs(vol-c.lastVolume) > 0.001
	shuffleChanged := st.Shuffle != c.lastShuffle
	loopChanged := loopStr != c.lastLoop

	c.lastStatus = statusStr
	c.lastTrackID = trackID
	c.lastLength = lengthUs
	c.lastVolume = vol
	c.lastShuffle = st.Shuffle
	c.lastLoop = loopStr
	c.mu.Unlock()

	// Position uses EmitFalse so updating it does not spam D-Bus signals.
	c.props.SetMust(ifacePlayer, "Position", posUs)
	if metaChanged {
		c.props.SetMust(ifacePlayer, "Metadata", buildMetadata(st, lengthUs))
	}
	if statusChanged {
		c.props.SetMust(ifacePlayer, "PlaybackStatus", statusStr)
	}
	if volChanged {
		c.props.SetMust(ifacePlayer, "Volume", vol)
	}
	if shuffleChanged {
		c.props.SetMust(ifacePlayer, "Shuffle", st.Shuffle)
	}
	if loopChanged {
		c.props.SetMust(ifacePlayer, "LoopStatus", loopStr)
	}
}

// EmitSeeked notifies D-Bus clients that the playback position jumped.
func (c *Controller) EmitSeeked(seconds float64) {
	if c == nil || c.conn == nil {
		return
	}
	posUs := int64(seconds * 1e6)
	if posUs < 0 {
		posUs = 0
	}
	if c.props != nil {
		c.props.SetMust(ifacePlayer, "Position", posUs)
	}
	_ = c.conn.Emit(objectPath, ifacePlayer+".Seeked", posUs)
}

func buildMetadata(st model.Status, lengthUs int64) map[string]dbus.Variant {
	if st.Current == nil {
		return map[string]dbus.Variant{
			"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")),
		}
	}
	s := st.Current
	artists := make([]string, 0, len(s.Artists))
	for _, ar := range s.Artists {
		if ar.Name != "" {
			artists = append(artists, ar.Name)
		}
	}
	if len(artists) == 0 {
		artists = []string{"未知歌手"}
	}
	m := map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath(fmt.Sprintf("/org/mpris/MediaPlayer2/ncmpv/track/%d", s.ID))),
		"xesam:title":   dbus.MakeVariant(s.Name),
		"xesam:artist":  dbus.MakeVariant(artists),
	}
	if s.Album.Name != "" {
		m["xesam:album"] = dbus.MakeVariant(s.Album.Name)
	}
	if s.Album.PicURL != "" {
		m["mpris:artUrl"] = dbus.MakeVariant(s.Album.PicURL)
	}
	if lengthUs > 0 {
		m["mpris:length"] = dbus.MakeVariant(lengthUs)
	}
	return m
}

func repeatToLoop(mode string) string {
	switch mode {
	case "one":
		return "Track"
	case "all":
		return "Playlist"
	default:
		return "None"
	}
}

func loopToRepeat(loop string) (string, bool) {
	switch loop {
	case "None":
		return "off", true
	case "Track":
		return "one", true
	case "Playlist":
		return "all", true
	default:
		return "", false
	}
}

func (c *Controller) export() error {
	rootMethods := map[string]any{
		"Raise": func() *dbus.Error { return nil },
		"Quit": func() *dbus.Error {
			if c.handler != nil {
				go c.handler.Quit()
			}
			return nil
		},
	}
	if err := c.conn.ExportMethodTable(rootMethods, objectPath, ifaceRoot); err != nil {
		return err
	}

	// Using ExportMethodTable avoids the go vet stdmethods false positive on Seek.
	playerMethods := map[string]any{
		"Play": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Play() }()
			}
			return nil
		},
		"Pause": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Pause() }()
			}
			return nil
		},
		"PlayPause": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Toggle() }()
			}
			return nil
		},
		"Stop": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Stop() }()
			}
			return nil
		},
		"Next": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Next() }()
			}
			return nil
		},
		"Previous": func() *dbus.Error {
			if c.handler != nil {
				go func() { _ = c.handler.Prev() }()
			}
			return nil
		},
		"Seek": func(offsetUs int64) *dbus.Error {
			if c.handler != nil {
				sec := float64(offsetUs) / 1e6
				go func() { _ = c.handler.SeekRelative(sec) }()
			}
			return nil
		},
		"SetPosition": func(_ dbus.ObjectPath, positionUs int64) *dbus.Error {
			if c.handler != nil {
				sec := float64(positionUs) / 1e6
				if sec < 0 {
					sec = 0
				}
				go func() { _ = c.handler.SeekAbsolute(sec) }()
			}
			return nil
		},
		"OpenUri": func(_ string) *dbus.Error { return nil },
	}
	if err := c.conn.ExportMethodTable(playerMethods, objectPath, ifacePlayer); err != nil {
		return err
	}

	propsSpec := prop.Map{
		ifaceRoot: {
			"CanQuit":             {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanRaise":            {Value: false, Writable: false, Emit: prop.EmitTrue},
			"HasTrackList":        {Value: false, Writable: false, Emit: prop.EmitTrue},
			"Identity":            {Value: "ncmpv", Writable: false, Emit: prop.EmitTrue},
			"DesktopEntry":        {Value: "ncmpv", Writable: false, Emit: prop.EmitTrue},
			"SupportedUriSchemes": {Value: []string{}, Writable: false, Emit: prop.EmitTrue},
			"SupportedMimeTypes":  {Value: []string{}, Writable: false, Emit: prop.EmitTrue},
		},
		ifacePlayer: {
			"PlaybackStatus": {Value: "Stopped", Writable: false, Emit: prop.EmitTrue},
			"LoopStatus": {
				Value:    "None",
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(ch *prop.Change) *dbus.Error {
					s, ok := ch.Value.(string)
					if !ok {
						return prop.ErrInvalidArg
					}
					mode, ok := loopToRepeat(s)
					if !ok {
						return prop.ErrInvalidArg
					}
					if c.handler != nil {
						go func() { _ = c.handler.SetRepeat(mode) }()
					}
					return nil
				},
			},
			"Rate": {Value: 1.0, Writable: true, Emit: prop.EmitTrue},
			"Shuffle": {
				Value:    false,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(ch *prop.Change) *dbus.Error {
					v, ok := ch.Value.(bool)
					if !ok {
						return prop.ErrInvalidArg
					}
					if c.handler != nil {
						go func() { _ = c.handler.SetShuffle(v) }()
					}
					return nil
				},
			},
			"Metadata": {Value: buildMetadata(model.Status{}, 0), Writable: false, Emit: prop.EmitTrue},
			"Volume": {
				Value:    0.8,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(ch *prop.Change) *dbus.Error {
					v, ok := ch.Value.(float64)
					if !ok {
						return prop.ErrInvalidArg
					}
					level := int(math.Round(v * 100))
					if level < 0 {
						level = 0
					}
					if level > 100 {
						level = 100
					}
					if c.handler != nil {
						go func() { _ = c.handler.SetVolume(level) }()
					}
					return nil
				},
			},
			"Position":      {Value: int64(0), Writable: false, Emit: prop.EmitFalse},
			"MinimumRate":   {Value: 1.0, Writable: false, Emit: prop.EmitTrue},
			"MaximumRate":   {Value: 1.0, Writable: false, Emit: prop.EmitTrue},
			"CanControl":    {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPlay":       {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPause":      {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanSeek":       {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanGoNext":     {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanGoPrevious": {Value: true, Writable: false, Emit: prop.EmitTrue},
		},
	}

	pr, err := prop.Export(c.conn, objectPath, propsSpec)
	if err != nil {
		return err
	}
	c.props = pr

	intro := &introspect.Node{
		Name: string(objectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: ifaceRoot,
				Methods: []introspect.Method{
					{Name: "Raise"},
					{Name: "Quit"},
				},
				Properties: pr.Introspection(ifaceRoot),
			},
			{
				Name: ifacePlayer,
				Methods: []introspect.Method{
					{Name: "Play"},
					{Name: "Pause"},
					{Name: "PlayPause"},
					{Name: "Stop"},
					{Name: "Next"},
					{Name: "Previous"},
					{Name: "Seek", Args: []introspect.Arg{{Name: "Offset", Type: "x", Direction: "in"}}},
					{Name: "SetPosition", Args: []introspect.Arg{
						{Name: "TrackId", Type: "o", Direction: "in"},
						{Name: "Position", Type: "x", Direction: "in"},
					}},
					{Name: "OpenUri", Args: []introspect.Arg{{Name: "Uri", Type: "s", Direction: "in"}}},
				},
				Signals: []introspect.Signal{
					{Name: "Seeked", Args: []introspect.Arg{{Name: "Position", Type: "x"}}},
				},
				Properties: pr.Introspection(ifacePlayer),
			},
		},
	}
	return c.conn.Export(introspect.NewIntrospectable(intro), objectPath, "org.freedesktop.DBus.Introspectable")
}
