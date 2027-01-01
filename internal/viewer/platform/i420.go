package platform

// i420 gives GStreamer's default layout for an even-sized I420 frame: the Y
// plane, then U and V, with each row padded to four bytes.
func i420(width, height int) (yPitch, uvPitch, size int) {
	yPitch = (width + 3) &^ 3
	uvPitch = (width/2 + 3) &^ 3
	return yPitch, uvPitch, yPitch*height + uvPitch*height
}
