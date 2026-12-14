package proto

// Entity messages: sensor, text sensor, binary sensor and switch. Field numbers
// are those of ESPHome's api.proto. They were written from the ESPHome source
// as the author remembers it, not read at the release tag, and are checked by
// the aioesphomeapi interop test. Unused fields (device_id and the like) are
// skipped when read and never written.

const (
	IDListEntitiesBinarySensorResponse = 12
	IDListEntitiesSensorResponse       = 16
	IDListEntitiesSwitchResponse       = 17
	IDListEntitiesTextSensorResponse   = 18
	IDBinarySensorStateResponse        = 21
	IDSensorStateResponse              = 25
	IDSwitchStateResponse              = 26
	IDTextSensorStateResponse          = 27
	IDSwitchCommandRequest             = 33
)

// Limits in bytes. The entity limits are ESPHome's own; MaxTextState is ours.
const (
	MaxObjectID    = 120
	MaxEntityName  = 120
	MaxIcon        = 63
	MaxDeviceClass = 47
	MaxUnit        = 63
	MaxTextState   = 1024
)

// Entity categories.
const (
	EntityCategoryNone       = 0
	EntityCategoryConfig     = 1
	EntityCategoryDiagnostic = 2
)

// Sensor state classes.
const (
	StateClassNone        = 0
	StateClassMeasurement = 1
)

// ListEntitiesBinarySensorResponse describes a binary sensor.
type ListEntitiesBinarySensorResponse struct {
	ObjectID          string // 1
	Key               uint32 // 2, fixed32
	Name              string // 3
	DeviceClass       string // 5
	IsStatus          bool   // 6
	DisabledByDefault bool   // 7
	Icon              string // 8
	EntityCategory    uint32 // 9
}

func (*ListEntitiesBinarySensorResponse) ID() uint32 { return IDListEntitiesBinarySensorResponse }

func (m *ListEntitiesBinarySensorResponse) Marshal() ([]byte, error) {
	var w Writer
	w.String(1, m.ObjectID, MaxObjectID)
	w.Fixed32(2, m.Key)
	w.String(3, m.Name, MaxEntityName)
	w.String(5, m.DeviceClass, MaxDeviceClass)
	w.Bool(6, m.IsStatus)
	w.Bool(7, m.DisabledByDefault)
	w.String(8, m.Icon, MaxIcon)
	w.Uint32(9, m.EntityCategory)
	return w.Result()
}

func (m *ListEntitiesBinarySensorResponse) Unmarshal(b []byte) error {
	var out ListEntitiesBinarySensorResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.ObjectID, err = f.String(MaxObjectID)
		case 2:
			out.Key, err = f.Fixed32()
		case 3:
			out.Name, err = f.String(MaxEntityName)
		case 5:
			out.DeviceClass, err = f.String(MaxDeviceClass)
		case 6:
			out.IsStatus, err = f.Bool()
		case 7:
			out.DisabledByDefault, err = f.Bool()
		case 8:
			out.Icon, err = f.String(MaxIcon)
		case 9:
			out.EntityCategory, err = f.Uint32()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// ListEntitiesSensorResponse describes a numeric sensor.
type ListEntitiesSensorResponse struct {
	ObjectID          string // 1
	Key               uint32 // 2, fixed32
	Name              string // 3
	Icon              string // 5
	UnitOfMeasurement string // 6
	AccuracyDecimals  uint32 // 7
	ForceUpdate       bool   // 8
	DeviceClass       string // 9
	StateClass        uint32 // 10
	DisabledByDefault bool   // 12
	EntityCategory    uint32 // 13
}

func (*ListEntitiesSensorResponse) ID() uint32 { return IDListEntitiesSensorResponse }

func (m *ListEntitiesSensorResponse) Marshal() ([]byte, error) {
	var w Writer
	w.String(1, m.ObjectID, MaxObjectID)
	w.Fixed32(2, m.Key)
	w.String(3, m.Name, MaxEntityName)
	w.String(5, m.Icon, MaxIcon)
	w.String(6, m.UnitOfMeasurement, MaxUnit)
	w.Uint32(7, m.AccuracyDecimals)
	w.Bool(8, m.ForceUpdate)
	w.String(9, m.DeviceClass, MaxDeviceClass)
	w.Uint32(10, m.StateClass)
	w.Bool(12, m.DisabledByDefault)
	w.Uint32(13, m.EntityCategory)
	return w.Result()
}

func (m *ListEntitiesSensorResponse) Unmarshal(b []byte) error {
	var out ListEntitiesSensorResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.ObjectID, err = f.String(MaxObjectID)
		case 2:
			out.Key, err = f.Fixed32()
		case 3:
			out.Name, err = f.String(MaxEntityName)
		case 5:
			out.Icon, err = f.String(MaxIcon)
		case 6:
			out.UnitOfMeasurement, err = f.String(MaxUnit)
		case 7:
			out.AccuracyDecimals, err = f.Uint32()
		case 8:
			out.ForceUpdate, err = f.Bool()
		case 9:
			out.DeviceClass, err = f.String(MaxDeviceClass)
		case 10:
			out.StateClass, err = f.Uint32()
		case 12:
			out.DisabledByDefault, err = f.Bool()
		case 13:
			out.EntityCategory, err = f.Uint32()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// ListEntitiesSwitchResponse describes a switch.
type ListEntitiesSwitchResponse struct {
	ObjectID          string // 1
	Key               uint32 // 2, fixed32
	Name              string // 3
	Icon              string // 5
	AssumedState      bool   // 6
	DisabledByDefault bool   // 7
	EntityCategory    uint32 // 8
	DeviceClass       string // 9
}

func (*ListEntitiesSwitchResponse) ID() uint32 { return IDListEntitiesSwitchResponse }

func (m *ListEntitiesSwitchResponse) Marshal() ([]byte, error) {
	var w Writer
	w.String(1, m.ObjectID, MaxObjectID)
	w.Fixed32(2, m.Key)
	w.String(3, m.Name, MaxEntityName)
	w.String(5, m.Icon, MaxIcon)
	w.Bool(6, m.AssumedState)
	w.Bool(7, m.DisabledByDefault)
	w.Uint32(8, m.EntityCategory)
	w.String(9, m.DeviceClass, MaxDeviceClass)
	return w.Result()
}

func (m *ListEntitiesSwitchResponse) Unmarshal(b []byte) error {
	var out ListEntitiesSwitchResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.ObjectID, err = f.String(MaxObjectID)
		case 2:
			out.Key, err = f.Fixed32()
		case 3:
			out.Name, err = f.String(MaxEntityName)
		case 5:
			out.Icon, err = f.String(MaxIcon)
		case 6:
			out.AssumedState, err = f.Bool()
		case 7:
			out.DisabledByDefault, err = f.Bool()
		case 8:
			out.EntityCategory, err = f.Uint32()
		case 9:
			out.DeviceClass, err = f.String(MaxDeviceClass)
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// ListEntitiesTextSensorResponse describes a text sensor.
type ListEntitiesTextSensorResponse struct {
	ObjectID          string // 1
	Key               uint32 // 2, fixed32
	Name              string // 3
	Icon              string // 5
	DisabledByDefault bool   // 6
	EntityCategory    uint32 // 7
	DeviceClass       string // 8
}

func (*ListEntitiesTextSensorResponse) ID() uint32 { return IDListEntitiesTextSensorResponse }

func (m *ListEntitiesTextSensorResponse) Marshal() ([]byte, error) {
	var w Writer
	w.String(1, m.ObjectID, MaxObjectID)
	w.Fixed32(2, m.Key)
	w.String(3, m.Name, MaxEntityName)
	w.String(5, m.Icon, MaxIcon)
	w.Bool(6, m.DisabledByDefault)
	w.Uint32(7, m.EntityCategory)
	w.String(8, m.DeviceClass, MaxDeviceClass)
	return w.Result()
}

func (m *ListEntitiesTextSensorResponse) Unmarshal(b []byte) error {
	var out ListEntitiesTextSensorResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.ObjectID, err = f.String(MaxObjectID)
		case 2:
			out.Key, err = f.Fixed32()
		case 3:
			out.Name, err = f.String(MaxEntityName)
		case 5:
			out.Icon, err = f.String(MaxIcon)
		case 6:
			out.DisabledByDefault, err = f.Bool()
		case 7:
			out.EntityCategory, err = f.Uint32()
		case 8:
			out.DeviceClass, err = f.String(MaxDeviceClass)
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// BinarySensorStateResponse is the state of a binary sensor.
type BinarySensorStateResponse struct {
	Key          uint32 // 1, fixed32
	State        bool   // 2
	MissingState bool   // 3, set when the state is not known
}

func (*BinarySensorStateResponse) ID() uint32 { return IDBinarySensorStateResponse }

func (m *BinarySensorStateResponse) Marshal() ([]byte, error) {
	var w Writer
	w.Fixed32(1, m.Key)
	w.Bool(2, m.State)
	w.Bool(3, m.MissingState)
	return w.Result()
}

func (m *BinarySensorStateResponse) Unmarshal(b []byte) error {
	var out BinarySensorStateResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.Key, err = f.Fixed32()
		case 2:
			out.State, err = f.Bool()
		case 3:
			out.MissingState, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// SensorStateResponse is the state of a numeric sensor.
type SensorStateResponse struct {
	Key          uint32  // 1, fixed32
	State        float32 // 2
	MissingState bool    // 3, set when the state is not known
}

func (*SensorStateResponse) ID() uint32 { return IDSensorStateResponse }

func (m *SensorStateResponse) Marshal() ([]byte, error) {
	var w Writer
	w.Fixed32(1, m.Key)
	w.Float32(2, m.State)
	w.Bool(3, m.MissingState)
	return w.Result()
}

func (m *SensorStateResponse) Unmarshal(b []byte) error {
	var out SensorStateResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.Key, err = f.Fixed32()
		case 2:
			out.State, err = f.Float32()
		case 3:
			out.MissingState, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// SwitchStateResponse is the state of a switch.
type SwitchStateResponse struct {
	Key   uint32 // 1, fixed32
	State bool   // 2
}

func (*SwitchStateResponse) ID() uint32 { return IDSwitchStateResponse }

func (m *SwitchStateResponse) Marshal() ([]byte, error) {
	var w Writer
	w.Fixed32(1, m.Key)
	w.Bool(2, m.State)
	return w.Result()
}

func (m *SwitchStateResponse) Unmarshal(b []byte) error {
	var out SwitchStateResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.Key, err = f.Fixed32()
		case 2:
			out.State, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// TextSensorStateResponse is the state of a text sensor.
type TextSensorStateResponse struct {
	Key          uint32 // 1, fixed32
	State        string // 2, at most MaxTextState bytes
	MissingState bool   // 3, set when the state is not known
}

func (*TextSensorStateResponse) ID() uint32 { return IDTextSensorStateResponse }

func (m *TextSensorStateResponse) Marshal() ([]byte, error) {
	var w Writer
	w.Fixed32(1, m.Key)
	w.String(2, m.State, MaxTextState)
	w.Bool(3, m.MissingState)
	return w.Result()
}

func (m *TextSensorStateResponse) Unmarshal(b []byte) error {
	var out TextSensorStateResponse
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.Key, err = f.Fixed32()
		case 2:
			out.State, err = f.String(MaxTextState)
		case 3:
			out.MissingState, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// SwitchCommandRequest asks to turn a switch on or off.
type SwitchCommandRequest struct {
	Key   uint32 // 1, fixed32
	State bool   // 2
}

func (*SwitchCommandRequest) ID() uint32 { return IDSwitchCommandRequest }

func (m *SwitchCommandRequest) Marshal() ([]byte, error) {
	var w Writer
	w.Fixed32(1, m.Key)
	w.Bool(2, m.State)
	return w.Result()
}

func (m *SwitchCommandRequest) Unmarshal(b []byte) error {
	var out SwitchCommandRequest
	err := decode(b, func(f Field) (err error) {
		switch f.Num {
		case 1:
			out.Key, err = f.Fixed32()
		case 2:
			out.State, err = f.Bool()
		}
		return err
	})
	if err != nil {
		return err
	}
	*m = out
	return nil
}

// newEntity returns an empty entity message for an id, or nil.
func newEntity(id uint32) Message {
	switch id {
	case IDListEntitiesBinarySensorResponse:
		return &ListEntitiesBinarySensorResponse{}
	case IDListEntitiesSensorResponse:
		return &ListEntitiesSensorResponse{}
	case IDListEntitiesSwitchResponse:
		return &ListEntitiesSwitchResponse{}
	case IDListEntitiesTextSensorResponse:
		return &ListEntitiesTextSensorResponse{}
	case IDBinarySensorStateResponse:
		return &BinarySensorStateResponse{}
	case IDSensorStateResponse:
		return &SensorStateResponse{}
	case IDSwitchStateResponse:
		return &SwitchStateResponse{}
	case IDTextSensorStateResponse:
		return &TextSensorStateResponse{}
	case IDSwitchCommandRequest:
		return &SwitchCommandRequest{}
	}
	return nil
}
