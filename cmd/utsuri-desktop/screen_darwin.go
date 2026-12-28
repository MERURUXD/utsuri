package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func wrap(buffer uintptr) ui.VideoPicture { return video.PicturePixelBuffer(buffer) }
