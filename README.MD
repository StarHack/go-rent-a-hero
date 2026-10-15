# go-rent-a-hero

This is a Go based rewrite of the game engine for [Rent-a-Hero (1998)](https://en.wikipedia.org/wiki/Rent-a-Hero_(1998_video_game)
) by neo Software. It was achieved by reverse-engineering the assembly code of the old 1998 executable.

## Dependencies

### The game

You need a copy of this game. Either:

- A physical CD
- A copy of the contents of the CD
- An image of the CD (iso, bin/cue, or a zip file containing an image)

### Native libraries

There's exactly one native dependency:

- SDL3

The *Releases* section of this project contains pre-built versions of this library for macOS, Windows, Linux. For other platforms you might have to compile it yourself.

## Running the pre-built binaries

- If you downloaded the pre-built macOS build, run `xattr -cr .` from the directory containing `rah` and `rahinstall`. For other systems you may skip this step.
- Run the command line tool `rahinstall` which prepares the `data` directory. It will unpack the InstallShield cabinet files and copy common data from the CD to the `./data/` directory.
  
  ```
  ./rahinstall RENT-A-HERO.ISO
  ```

- Run the game
  
  ```
  ./rah
  ```

## Building from source

If you prefer to build/run this from source, you may proceed as follows:

### Building

- ```
  go build -o rahinstall ./cmd/rahinstall
  go build -o rah ./cmd/rah
  ```

### Running

- ``` 
  go run ./cmd/rahinstall RENTAHERO.ISO data
  go run cmd/rah/main.go
  ```
