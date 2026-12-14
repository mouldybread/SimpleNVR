package proto

import "errors"

// Message ids. Ids 3 and 4 (password login) are reserved and never used.
const (
	IDHelloRequest               = 1
	IDHelloResponse              = 2
	IDDisconnectRequest          = 5
	IDDisconnectResponse         = 6
	IDPingRequest                = 7
	IDPingResponse               = 8
	IDDeviceInfoRequest          = 9
	IDDeviceInfoResponse         = 10
	IDListEntitiesRequest        = 11
	IDListEntitiesDoneResponse   = 19
	IDSubscribeStatesRequest     = 20
	IDDeviceCapabilitiesRequest  = 149
	IDDeviceCapabilitiesResponse = 150
)

// Limits in bytes. The device info limits are ESPHome's own.
const (
	MaxClientInfo      = 255
	MaxServerInfo      = 32
	MaxName            = 31
	MaxMACAddress      = 17
	MaxESPHomeVersion  = 32
	MaxCompilationTime = 25
	MaxModel           = 127
	MaxManufacturer    = 20
	MaxFriendlyName    = 120
)

// ErrBadMAC is returned for a MAC address that is not like AA:BB:CC:DD:EE:FF.
var ErrBadMAC = errors.New("proto: invalid MAC address")

// Message is one API message.
type Message interface {
	ID() uint32
	Marshal() ([]byte, error)
	Unmarshal([]byte) error
}

type empty struct{}

func (empty) Marshal() ([]byte, error) { return nil, nil }
func (empty) Unmarshal(b []byte) error {
	return decode(b, func(Field) error { return nil })
}

// Messages with no fields.
type (
	DisconnectResponse        struct{ empty }
	PingRequest               struct{ empty }
	PingResponse              struct{ empty }
	DeviceInfoRequest         struct{ empty }
	ListEntitiesRequest       struct{ empty }
	ListEntitiesDoneResponse  struct{ empty }
	SubscribeStatesRequest    struct{ empty }
	DeviceCapabilitiesRequest struct{ empty }
	// DeviceCapabilitiesResponse has only optional fields and none is sent.
	DeviceCapabilitiesResponse struct{ empty }
)

func (*DisconnectResponse) ID() uint32          { return IDDisconnectResponse }
func (*PingRequest) ID() uint32                 { return IDPingRequest }
func (*PingResponse) ID() uint32                { return IDPingResponse }
func (*DeviceInfoRequest) ID() uint32           { return IDDeviceInfoRequest }
func (*ListEntitiesRequest) ID() uint32         { return IDListEntitiesRequest }
func (*ListEntitiesDoneResponse) ID() uint32    { return IDListEntitiesDoneResponse }
func (*SubscribeStatesRequest) ID() uint32      { return IDSubscribeStatesRequest }
func (*DeviceCapabilitiesRequest) ID() uint32   { return IDDeviceCapabilitiesRequest }
func (*DeviceCapabilitiesResponse) ID() uint32  { return IDDeviceCapabilitiesResponse }

// HelloRequest is the first message a client sends.
type HelloRequest struct {
	ClientInfo               string // 1
	APIVersionMajor          uint32 // 2
	APIVersionMinor          uint32 // 3
	OutgoingConnectionTarget bool   // 4, read and ignored by the server
}

func (*HelloRequest) ID() uint32 { return IDHelloRequest }

func (m *HelloRequest) Marshal() ([]byte, error) {
	var w Writer
	w.String(1, m.ClientInfo, MaxClientInfo)
	w.Uint32(2, m.APIVersionMajor)
	w.Uint32(3, m.APIVersionMinor)
	w.Bool(4, m.OutgoingConnectionTarget)
	return w.Result()
}

func (m *HelloRequest) Unmarshal(b []byte) error {
	var out HelloRequest
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.ClientInfo, err = f.String(MaxClientInfo)
		case 2:
			out.APIVersionMajor, err = f.Uint32()
		case 3:
			out.APIVersionMinor, err = f.Uint32()
		case 4:
			out.OutgoingConnectionTarget, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// HelloResponse answers HelloRequest.
type HelloResponse struct {
	APIVersionMajor   uint32 // 1
	APIVersionMinor   uint32 // 2
	ServerInfo        string // 3, at most 32 bytes
	Name              string // 4, at most 31 bytes
	KeepaliveInterval uint32 // 5, newer than ESPHome 2026.11.3; the server does not send it
}

func (*HelloResponse) ID() uint32 { return IDHelloResponse }

func (m *HelloResponse) Marshal() ([]byte, error) {
	var w Writer
	w.Uint32(1, m.APIVersionMajor)
	w.Uint32(2, m.APIVersionMinor)
	w.String(3, m.ServerInfo, MaxServerInfo)
	w.String(4, m.Name, MaxName)
	w.Uint32(5, m.KeepaliveInterval)
	return w.Result()
}

func (m *HelloResponse) Unmarshal(b []byte) error {
	var out HelloResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.APIVersionMajor, err = f.Uint32()
		case 2:
			out.APIVersionMinor, err = f.Uint32()
		case 3:
			out.ServerInfo, err = f.String(MaxServerInfo)
		case 4:
			out.Name, err = f.String(MaxName)
		case 5:
			out.KeepaliveInterval, err = f.Uint32()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// DisconnectRequest asks to close the connection. Reason 0 is unspecified and
// 1 is "provisioning closed".
type DisconnectRequest struct {
	Reason uint32 // 1
}

func (*DisconnectRequest) ID() uint32 { return IDDisconnectRequest }

func (m *DisconnectRequest) Marshal() ([]byte, error) {
	var w Writer
	w.Uint32(1, m.Reason)
	return w.Result()
}

func (m *DisconnectRequest) Unmarshal(b []byte) error {
	var out DisconnectRequest
	err := decode(b, func(f Field) (err error) {
		if f.Num == 1 {
			out.Reason, err = f.Uint32()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// DeviceInfoResponse describes the device. Only the fields SimpleNVR sends are
// here; others are skipped when read.
type DeviceInfoResponse struct {
	Name                   string // 2, at most 31
	MACAddress             string // 3, like AA:BB:CC:DD:EE:FF
	ESPHomeVersion         string // 4, at most 32
	CompilationTime        string // 5, at most 25
	Model                  string // 6, at most 127
	Manufacturer           string // 12, at most 20
	FriendlyName           string // 13, at most 120
	APIEncryptionSupported bool   // 19
}

func (*DeviceInfoResponse) ID() uint32 { return IDDeviceInfoResponse }

func validMAC(s string) bool {
	if s == "" {
		return true
	}
	if len(s) != 17 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i%3 == 2 {
			if c != ':' {
				return false
			}
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (m *DeviceInfoResponse) Marshal() ([]byte, error) {
	if !validMAC(m.MACAddress) {
		return nil, ErrBadMAC
	}
	var w Writer
	w.String(2, m.Name, MaxName)
	w.String(3, m.MACAddress, MaxMACAddress)
	w.String(4, m.ESPHomeVersion, MaxESPHomeVersion)
	w.String(5, m.CompilationTime, MaxCompilationTime)
	w.String(6, m.Model, MaxModel)
	w.String(12, m.Manufacturer, MaxManufacturer)
	w.String(13, m.FriendlyName, MaxFriendlyName)
	w.Bool(19, m.APIEncryptionSupported)
	return w.Result()
}

func (m *DeviceInfoResponse) Unmarshal(b []byte) error {
	var out DeviceInfoResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 2:
			out.Name, err = f.String(MaxName)
		case 3:
			out.MACAddress, err = f.String(MaxMACAddress)
			if err == nil && !validMAC(out.MACAddress) {
				err = ErrBadMAC
			}
		case 4:
			out.ESPHomeVersion, err = f.String(MaxESPHomeVersion)
		case 5:
			out.CompilationTime, err = f.String(MaxCompilationTime)
		case 6:
			out.Model, err = f.String(MaxModel)
		case 12:
			out.Manufacturer, err = f.String(MaxManufacturer)
		case 13:
			out.FriendlyName, err = f.String(MaxFriendlyName)
		case 19:
			out.APIEncryptionSupported, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// New returns an empty message for a message id, or nil for an id this server
// does not know. Ids 3, 4, 124, 125, 163 and 164 are deliberately unknown.
func New(id uint32) Message {
	switch id {
	case IDHelloRequest:
		return &HelloRequest{}
	case IDHelloResponse:
		return &HelloResponse{}
	case IDDisconnectRequest:
		return &DisconnectRequest{}
	case IDDisconnectResponse:
		return &DisconnectResponse{}
	case IDPingRequest:
		return &PingRequest{}
	case IDPingResponse:
		return &PingResponse{}
	case IDDeviceInfoRequest:
		return &DeviceInfoRequest{}
	case IDDeviceInfoResponse:
		return &DeviceInfoResponse{}
	case IDListEntitiesRequest:
		return &ListEntitiesRequest{}
	case IDListEntitiesDoneResponse:
		return &ListEntitiesDoneResponse{}
	case IDSubscribeStatesRequest:
		return &SubscribeStatesRequest{}
	case IDDeviceCapabilitiesRequest:
		return &DeviceCapabilitiesRequest{}
	case IDDeviceCapabilitiesResponse:
		return &DeviceCapabilitiesResponse{}
	}
	return newEntity(id)
}
