package platform

import "testing"

func TestWaylandGraphics(t *testing.T) {
	for _, name := range []string{"SDL_RENDER_DRIVER", "SDL_VIDEO_GL_DRIVER", "SDL_VIDEO_EGL_DRIVER"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct {
		name              string
		egl, gl, es, want bool
	}{
		{"desktop", true, true, false, true},
		{"GLES fallback", true, false, true, true},
		{"missing EGL", false, true, true, false},
		{"missing GL", true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			libs := map[string]bool{"libEGL.so.1": tc.egl, "libGL.so.1": tc.gl, "libGLESv2.so.2": tc.es}
			var selected string
			var open int
			a := sdlAPI{
				loadObject: func(name string) uintptr {
					if !libs[name] {
						return 0
					}
					open++
					return 1
				},
				unloadObject: func(uintptr) { open-- },
				hint: func(key, value string) int32 {
					if key == "SDL_RENDER_DRIVER" {
						selected = value
					}
					return 1
				},
			}
			if a.waylandGraphics() != tc.want || open != 0 || (selected == "opengles2") != (tc.want && !tc.gl) {
				t.Fatal("wrong Wayland renderer selection", selected, open)
			}
		})
	}
}
