# Optional color emoji font

Cards support color emoji in track/artist names when an Apple Color Emoji font
is available on disk. The font is ~116 MB, which is over GitHub's 100 MB file
limit, so it is **not committed** (see `.gitignore`).

To enable emoji rendering, copy `AppleColorEmoji-Linux.ttf` into this directory:

```
pymouse/assets/fonts/emoji/AppleColorEmoji-Linux.ttf
```

The bot loads it at startup on demand and silently falls back to the regular
card font when the file is missing, so this is optional in development.
