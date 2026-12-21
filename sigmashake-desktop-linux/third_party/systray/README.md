# Systray (SigmaShake patched copy)

This directory is a Linux-only copy of fyne.io/systray v1.12.2 with one change:
the read lock stays held over the click send in `systrayMenuItemSelected`.
The upstream LICENSE is kept. See `SIGMASHAKE-PATCH.md`.
