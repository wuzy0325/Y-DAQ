module yx-daq

go 1.20

require (
	github.com/go-pdf/fpdf v0.9.0
	github.com/wailsapp/wails/v3 v3.0.0-alpha.89
	golang.org/x/exp v0.0.0-20230522175609-2e198f4a06a1
)

replace github.com/wailsapp/wails/v3 => ./win7/wailsstub
