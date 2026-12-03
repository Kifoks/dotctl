package main

// Regenerate the Windows resource objects after editing dotctl.manifest.
//
//go:generate go run ../../internal/rsrcgen -manifest dotctl.manifest -arch amd64 -o rsrc_windows_amd64.syso
//go:generate go run ../../internal/rsrcgen -manifest dotctl.manifest -arch arm64 -o rsrc_windows_arm64.syso
