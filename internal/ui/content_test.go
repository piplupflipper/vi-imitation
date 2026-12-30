package ui

import (
	"reflect"
	"testing"
)

// fillNonZero は、v をゼロ値でない値にする。構造体は、書き込めるフィールドを全部埋める。
func fillNonZero(t *testing.T, v reflect.Value) {
	t.Helper()
	switch k := v.Kind(); {
	case k == reflect.Bool:
		v.SetBool(true)
	case v.CanInt():
		v.SetInt(1)
	case k == reflect.String:
		v.SetString("x")
	case k == reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
	case k == reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
	case k == reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
	case k == reflect.Interface:
		v.Set(reflect.ValueOf(emptyText{}))
	case k == reflect.Struct:
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				fillNonZero(t, f)
			}
		}
	default:
		t.Fatalf("%v の値を作れない", v.Type())
	}
}

// Frame と Content、Frame と body に同じ名前のフィールドがあれば、型が同じで、newBody が Frame の値を写す。
// Frame に無い Content のフィールド（SmoothScroll、ShowTail）は、画面の全体ではゼロ値のままにする。
func TestFrameContentCopiesAll(t *testing.T) {
	f := &Frame{}
	src := reflect.ValueOf(f).Elem()
	fillNonZero(t, src)
	b := newBody(f)
	check := func(dst reflect.Value) {
		for i := range dst.NumField() {
			name := dst.Type().Field(i).Name
			if name == "Content" {
				continue
			}
			want := src.FieldByName(name)
			switch {
			case !want.IsValid() && !dst.Field(i).IsZero():
				t.Errorf("Frame に無い %v.%s がゼロ値でない", dst.Type(), name)
			case !want.IsValid():
			case want.Type() != dst.Field(i).Type():
				t.Errorf("%s の型: Frame は %v、%v は %v", name, want.Type(), dst.Type(), dst.Field(i).Type())
			case !reflect.DeepEqual(want.Interface(), dst.Field(i).Interface()):
				t.Errorf("%v.%s に Frame の値が入っていない", dst.Type(), name)
			}
		}
	}
	check(reflect.ValueOf(b).Elem())
	check(reflect.ValueOf(&b.Content).Elem())
}
