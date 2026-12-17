# Apple Music on Discord

`am-bridge` shows the song you’re playing in Apple Music on your Discord profile, along with the artist, album cover, and time remaining. Pause the song and the activity disappears on the next check.

## Download for macOS 12 or later

[Apple Silicon (M-series)](https://github.com/nihal-forreaal/applemusicdiscord/releases/download/v1.0.1/am-bridge-v1.0.1-macOS-Apple-Silicon.tar.gz) · [Intel](https://github.com/nihal-forreaal/applemusicdiscord/releases/download/v1.0.1/am-bridge-v1.0.1-macOS-Intel.tar.gz) · [Release notes and checksums](https://github.com/nihal-forreaal/applemusicdiscord/releases/tag/v1.0.1)

If you’re unsure which download to pick, check **Apple menu → About This Mac**.

1. Open the Discord desktop app and play a song in Music.
2. Double-click the downloaded archive to unpack it.
3. Open Terminal, drag the extracted `am-bridge` file into the window, and press Return.
4. Allow access to Music if macOS asks.

Leave Terminal open while you listen. Press **Control-C** to stop sharing.

The downloads include a Discord application ID. You only need Go if you build from source. The binaries aren’t signed with an Apple Developer ID or notarized, so macOS may block them.

## If your song doesn’t show up

The bridge checks Music every 10 seconds. If you’ve waited that long, check that Discord’s desktop app is running and activity sharing is enabled. On your Mac, check **Privacy & Security → Automation** for Terminal’s access to Music.

If artwork is missing, the bridge retries every 30 seconds while the song plays. It only uses a cover when the artist and album both match. The bridge sends the artist and album name to Apple’s iTunes Search API to find the cover. Playback details go to the local Discord app.

## Build from source

With Go 1.25.4 or later installed, run

```sh
git clone https://github.com/nihal-forreaal/applemusicdiscord.git
cd applemusicdiscord
go build -o am-bridge .
./am-bridge
```

To start the bridge at login, stop the Terminal copy and run `./install.sh` from the repository. It builds the binary in `~/.local/bin` and installs a LaunchAgent for your account. Logs go to `/tmp/am-bridge.log`.

## License

[MIT](LICENSE). The Discord client includes code adapted from [rich-go](https://github.com/hugolgst/rich-go) under its [MIT license](discord/LICENSE).
