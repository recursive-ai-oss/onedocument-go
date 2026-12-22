package drawing

import "recursiveai.org/go/onedocument/markup"

// Rotation3D is a rotation in three dimensions, a:rot.
type Rotation3D struct{ Latitude, Longitude, Revolution Angle }

// Scene3D is a:scene3d: the camera that looks at a shape and the light on it.
type Scene3D struct {
	Camera         string // ST_PresetCameraType, such as "orthographicFront"
	FieldOfView    Opt[Angle]
	Zoom           Percentage
	CameraRotation Opt[Rotation3D]
	LightRig       string // ST_LightRigType, such as "threePt"
	LightDirection string // "tl", "t", "tr", …
	LightRotation  Opt[Rotation3D]
}

// Bevel is a bevelled edge of a shape's front or back face.
type Bevel struct {
	Width, Height EMU
	Preset        string // "circle", "relaxedInset", …
}

// Shape3D is a:sp3d: the depth, edges and material of a shape.
type Shape3D struct {
	Z, ExtrusionHeight, ContourWidth EMU
	Material                         string // ST_PresetMaterialType
	TopBevel, BottomBevel            Opt[Bevel]
	ExtrusionColor, ContourColor     Color
}

func rotation3D(n markup.Node) Opt[Rotation3D] {
	r := dml(n, "rot")
	return Opt[Rotation3D]{Rotation3D{angleAttr(r, "lat").Value, angleAttr(r, "lon").Value, angleAttr(r, "rev").Value}, !r.IsZero()}
}

// ParseScene3D reads a:scene3d; it reports false for the zero node.
func ParseScene3D(n markup.Node) (Scene3D, bool) {
	camera, light := dml(n, "camera"), dml(n, "lightRig")
	return Scene3D{
		Camera: attr(camera, "prst"), FieldOfView: angleAttr(camera, "fov"), Zoom: pctAttr(camera, "zoom").Or(Percent100),
		CameraRotation: rotation3D(camera), LightRig: attr(light, "rig"), LightDirection: attr(light, "dir"),
		LightRotation: rotation3D(light),
	}, !n.IsZero()
}

// ParseShape3D reads a:sp3d; it reports false for the zero node.
func ParseShape3D(n markup.Node) (Shape3D, bool) {
	bevel := func(name string) Opt[Bevel] {
		b := dml(n, name)
		return Opt[Bevel]{Bevel{emuAttr(b, "w").Or(76200), emuAttr(b, "h").Or(76200), str(b, "prst").Or("circle")}, !b.IsZero()}
	}
	return Shape3D{
		Z: emuAttr(n, "z").Value, ExtrusionHeight: emuAttr(n, "extrusionH").Value, ContourWidth: emuAttr(n, "contourW").Value,
		Material: str(n, "prstMaterial").Or("warmMatte"), TopBevel: bevel("bevelT"), BottomBevel: bevel("bevelB"),
		ExtrusionColor: colorIn(dml(n, "extrusionClr")), ContourColor: colorIn(dml(n, "contourClr")),
	}, !n.IsZero()
}

func (w *xw) rotation3D(r Opt[Rotation3D]) {
	if r.Set {
		w.leaf("rot", "lat", itoa(r.Value.Latitude), "lon", itoa(r.Value.Longitude), "rev", itoa(r.Value.Revolution))
	}
}

// XML returns the a:scene3d element.
func (s Scene3D) XML() string {
	var w xw
	w.start("scene3d")
	w.start("camera", "prst", s.Camera, "fov", optItoa(s.FieldOfView), "zoom", unless(s.Zoom, Percent100))
	w.rotation3D(s.CameraRotation)
	w.end()
	w.start("lightRig", "rig", s.LightRig, "dir", s.LightDirection)
	w.rotation3D(s.LightRotation)
	w.end()
	w.end()
	return w.String()
}

// XML returns the a:sp3d element.
func (s Shape3D) XML() string {
	var w xw
	material := s.Material
	if material == "warmMatte" {
		material = ""
	}
	w.start("sp3d", "z", unless(s.Z, 0), "extrusionH", unless(s.ExtrusionHeight, 0),
		"contourW", unless(s.ContourWidth, 0), "prstMaterial", material)
	for _, b := range []struct {
		name  string
		bevel Opt[Bevel]
	}{{"bevelT", s.TopBevel}, {"bevelB", s.BottomBevel}} {
		if v := b.bevel.Value; b.bevel.Set {
			preset := v.Preset
			if preset == "circle" {
				preset = ""
			}
			w.leaf(b.name, "w", unless(v.Width, 76200), "h", unless(v.Height, 76200), "prst", preset)
		}
	}
	for _, c := range []struct {
		name  string
		color Color
	}{{"extrusionClr", s.ExtrusionColor}, {"contourClr", s.ContourColor}} {
		if c.color.IsSet() {
			w.start(c.name)
			c.color.write(&w)
			w.end()
		}
	}
	w.end()
	return w.String()
}

// Resolve returns the shape properties with their colours absolute.
func (s Shape3D) Resolve(ctx ColorContext) Shape3D {
	s.ExtrusionColor, s.ContourColor = s.ExtrusionColor.Absolute(ctx), s.ContourColor.Absolute(ctx)
	return s
}

// Scene3D returns a:scene3d; false when there is none.
func (s ShapeProperties) Scene3D() (Scene3D, bool) { return ParseScene3D(dml(s.Node, "scene3d")) }

// SetScene3D replaces a:scene3d, and removes it when v is unset. A scene that
// is unchanged keeps its backdrop and extensions.
func (s ShapeProperties) SetScene3D(v Opt[Scene3D]) error {
	frag := ""
	if v.Set {
		frag = v.Value.XML()
		if old, ok := s.Scene3D(); ok && old == v.Value {
			return nil
		}
	}
	return shapeSlots.replace(s.Node, slotScene, frag)
}

// Shape3D returns a:sp3d; false when there is none.
func (s ShapeProperties) Shape3D() (Shape3D, bool) { return ParseShape3D(dml(s.Node, "sp3d")) }

// SetShape3D replaces a:sp3d, and removes it when v is unset.
func (s ShapeProperties) SetShape3D(v Opt[Shape3D]) error {
	frag := ""
	if v.Set {
		frag = v.Value.XML()
		if old, ok := s.Shape3D(); ok && old.XML() == frag {
			return nil
		}
	}
	return shapeSlots.replace(s.Node, slotShape3D, frag)
}
