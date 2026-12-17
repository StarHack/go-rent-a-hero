// Command rah is the game executable: scene transitions and location
// scripting (Milestone 5) over click-to-walk movement, speech and
// inventory, growing into the full point-and-click engine.
package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jupiterrider/purego-sdl3/sdl"
	"github.com/wok/rent-a-hero/internal/assets"
	"github.com/wok/rent-a-hero/internal/audio"
	"github.com/wok/rent-a-hero/internal/config"
	"github.com/wok/rent-a-hero/internal/datapath"
	"github.com/wok/rent-a-hero/internal/engine"
	"github.com/wok/rent-a-hero/internal/formats/szn"
	"github.com/wok/rent-a-hero/internal/game"
	"github.com/wok/rent-a-hero/internal/recorder"
	"github.com/wok/rent-a-hero/internal/render"
	"github.com/wok/rent-a-hero/internal/text"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "rah:", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) > 1 {
		return fmt.Errorf("usage: rah [savegame]")
	}

	saveGamePath := ""
	if len(args) == 1 {
		saveGamePath = args[0]
	}

	configFile, err := datapath.Resolve("config.ini")
	if err != nil {
		return err
	}

	paths, err := loadGamePaths("data/LOC01", "data/Common")
	if err != nil {
		return err
	}

	cfg, err := config.Load(configFile)
	if err != nil {
		return err
	}

	scene := cfg.InitScene
	if scene == "" {
		scene = "114"
	}

	var audioEngine audio.Engine
	if !cfg.EnableSound {
		log.Printf("audio: disabled via config.ini's enable_sound = 0, running silent")
		audioEngine = audio.NewNullEngine()
	} else if otoEngine, err := audio.NewOtoEngine(44100); err != nil {
		log.Printf("audio: no device available (%v), running silent", err)
		audioEngine = audio.NewNullEngine()
	} else {
		audioEngine = otoEngine
	}
	defer audioEngine.Close()

	windowWidth := int32(render.LogicalWidth * 2)
	windowHeight := int32(render.LogicalHeight * 2)

	r, err := render.New("Rent-A-Hero", windowWidth, windowHeight, cfg.FullScreen)
	if err != nil {
		return err
	}
	defer r.Close()
	defer func() {
		if screenRecording.recorder != nil {
			screenRecording.toggleRecording()
		}
	}()

	r.SetDebugAreas(cfg.DebugHotSpots)
	r.SetDebugArea(cfg.DebugArea)

	language := selectGameLanguage(paths.Common)
	itemText, err := loadInventoryText(paths.Common, language)
	if err != nil {
		return err
	}

	idx, err := assets.NewIndex(paths.Location, paths.Common, paths.CommonCD)
	if err != nil {
		return fmt.Errorf("build asset index: %w", err)
	}

	initialLocation := 1
	var initialController game.Controller = game.LOC01Controller{}
	if strings.EqualFold(filepath.Base(filepath.Clean(paths.Location)), "LOC02") {
		initialLocation = 2
		initialController = game.LOC02Controller{}
	}
	saveRoot, err := game.SaveGamesDir()
	if err != nil {
		return err
	}

	launchScene := scene
	launchSave := saveGamePath
	startFresh := false
	for {
		var session *game.Session
		if startFresh {
			session = game.NewSessionWithoutSaveGame(idx, audioEngine, initialController, initialLocation)
		} else {
			session = game.NewSessionWithSaveGamePath(idx, audioEngine, initialController, initialLocation, launchSave)
		}
		session.SetLocationResolver(paths.locationResolver())
		session.SetStretchVideo(cfg.StretchVideo)

		phase := game.PhaseGameplay
		if !session.HasLoadedSave() {
			phase = game.ResolveLaunchPhase(launchScene)
		}

		if phase <= game.PhaseIntro116 {
			quit, err := playLaunchCinematics(r, audioEngine, paths, itemText, cfg.StretchVideo, phase, launchScene, cfg.SceneFadeOutMS, cfg.SceneFadeInMS)
			audioEngine.StopAll()
			if err != nil {
				return fmt.Errorf("play intro: %w", err)
			}
			if quit {
				return nil
			}
		}

		gameplayScene := launchScene
		if phase != game.PhaseGameplay {
			gameplayScene = postIntroLandingScene
			session.PrepareReturnHomeFirstEncounter()
		}
		if err := session.LoadInitialScene(gameplayScene); err != nil {
			return fmt.Errorf("load initial scene %q: %w", gameplayScene, err)
		}

		drainSession(session)

		ui := &uiState{session: session, idx: idx, itemText: itemText, hoverSlot: -1, dataRoot: filepath.Dir(paths.Common), saveRoot: saveRoot, audioEngine: audioEngine, newGameScene: postIntroLandingScene, menuLanguage: language, fadeOutSeconds: float64(cfg.SceneFadeOutMS) / 1000, fadeInSeconds: float64(cfg.SceneFadeInMS) / 1000}
		_, err = ui.runInteractive(r)
		if err != nil {
			return err
		}
		if !ui.menuRestart {
			return nil
		}
		log.Printf("new game: discarding previous session and launching scene 114")
		audioEngine.StopAll()
		launchSave = ""
		launchScene = "114"
		startFresh = true
	}
}

func loadInventoryText(commonDir, lang string) (*text.InventoryText, error) {
	data, err := os.ReadFile(filepath.Join(commonDir, "DefInvent."+lang))
	if err != nil {
		return nil, fmt.Errorf("read DefInvent.%s: %w", lang, err)
	}

	itemText, err := text.ParseInventoryText(data)
	if err != nil {
		return nil, fmt.Errorf("parse DefInvent.%s: %w", lang, err)
	}

	return itemText, nil
}

func selectGameLanguage(commonDir string) string {
	entries, err := os.ReadDir(commonDir)
	if err != nil {
		return "eng"
	}
	available := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) <= len("DefInvent.") || !strings.EqualFold(name[:len("DefInvent.")], "DefInvent.") {
			continue
		}
		available[strings.ToLower(name[len("DefInvent."):])] = true
	}
	for _, lang := range []string{"eng", "en", "ger", "deu", "de", "fre", "fra", "fr", "spa", "es", "ita", "it"} {
		if available[lang] {
			return lang
		}
	}
	for lang := range available {
		return lang
	}
	return "eng"
}

func binarySaveGameDir() (string, error) {
	return game.SaveGamesDir()
}

const fixedTimestep = 1.0 / 60.0

// gamePaths holds resolved absolute asset directories (repo cwd or next to
// the .app bundle — see internal/datapath).
type gamePaths struct {
	Location string
	Common   string
	CommonCD string
	Intro    string
	Loc35    string
	Loc37    string
	Loc02    string
	Loc03    string
	Loc04    string
	Loc05    string
	Loc06    string
	Loc07    string
	Loc10    string
	Loc15    string
	Loc28    string
	Loc29    string
	Loc30    string
	Loc31    string
}

func loadGamePaths(locationFlag, commonFlag string) (gamePaths, error) {
	var p gamePaths
	var err error

	if p.Location, err = datapath.Resolve(locationFlag); err != nil {
		return p, fmt.Errorf("location: %w", err)
	}
	if p.Common, err = datapath.Resolve(commonFlag); err != nil {
		return p, fmt.Errorf("common: %w", err)
	}

	resolve := func(name, rel string) (string, error) {
		abs, err := datapath.Resolve(rel)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		return abs, nil
	}

	if p.CommonCD, err = resolve("commonCD", commonCDDir); err != nil {
		return p, err
	}
	if p.Intro, err = resolve("intro", introLocationDir); err != nil {
		return p, err
	}
	if p.Loc35, err = resolve("loc35", loc35Dir); err != nil {
		return p, err
	}
	if p.Loc37, err = resolve("loc37", loc37Dir); err != nil {
		return p, err
	}
	if p.Loc02, err = resolve("loc02", loc02Dir); err != nil {
		return p, err
	}
	if p.Loc03, err = resolve("loc03", loc03Dir); err != nil {
		return p, err
	}
	if p.Loc04, err = resolve("loc04", loc04Dir); err != nil {
		return p, err
	}
	if p.Loc05, err = resolve("loc05", loc05Dir); err != nil {
		return p, err
	}
	if p.Loc06, err = resolve("loc06", loc06Dir); err != nil {
		return p, err
	}
	if p.Loc07, err = resolve("loc07", loc07Dir); err != nil {
		return p, err
	}
	if p.Loc10, err = resolve("loc10", loc10Dir); err != nil {
		return p, err
	}
	if p.Loc15, err = resolve("loc15", loc15Dir); err != nil {
		return p, err
	}
	if p.Loc28, err = resolve("loc28", loc28Dir); err != nil {
		return p, err
	}
	if p.Loc29, err = resolve("loc29", loc29Dir); err != nil {
		return p, err
	}
	if p.Loc30, err = resolve("loc30", loc30Dir); err != nil {
		return p, err
	}
	if p.Loc31, err = resolve("loc31", loc31Dir); err != nil {
		return p, err
	}

	return p, nil
}

func (p gamePaths) locationResolver() func(location int) (*assets.Index, game.Controller, error) {
	return func(location int) (*assets.Index, game.Controller, error) {
		var dir string
		var controller game.Controller

		switch location {
		case 1:
			dir, controller = p.Location, game.LOC01Controller{}
		case 2:
			dir, controller = p.Loc02, game.LOC02Controller{}
		case 4:
			dir, controller = p.Loc04, game.LOC04Controller{}
		case 5:
			dir, controller = p.Loc05, game.LOC05Controller{}
		case 7:
			dir, controller = p.Loc07, game.LOC07Controller{}
		case 10:
			dir, controller = p.Loc10, game.LOC10Controller{}
		case 15:
			dir, controller = p.Loc15, game.LOC15Controller{}
		case 28:
			dir, controller = p.Loc28, game.LOC28Controller{}
		case 29:
			dir, controller = p.Loc29, game.LOC29Controller{}
		case 30:
			dir, controller = p.Loc30, game.LOC30Controller{}
		case 3:
			dir, controller = p.Loc03, game.LOC03Controller{}
		case 6:
			dir, controller = p.Loc06, game.LOC06Controller{}
		case 31:
			dir, controller = p.Loc31, game.LOC31Controller{}
		default:
			return nil, nil, fmt.Errorf("no known asset directory for location %d", location)
		}

		idx, err := assets.NewIndex(dir, p.Common, p.CommonCD)
		if err != nil {
			return nil, nil, err
		}
		return idx, controller, nil
	}
}

// introLocationDir is Location 40's fixed asset directory, per
// agents/scenes/01_INTRO.MD's dispatch of the launch transition to
// "Location: 0x28 = 40". Unlike --location (the location under active
// development), this is the original game's own hardcoded launch target,
// so it is not exposed as a flag.
const introLocationDir = "data/LOC40"

// commonCDDir holds assets that ship on the game CD rather than under the
// installed --common directory: many of Scene 114's cue-sheet SFX (cannon
// fire, explosions, bombs, fire, sword, mobile-down, gong -- see
// 01_INTRO.MD "Complete Scene-114 SFX cue sheet"), and Location 35's
// Gen_Black.bmp backdrop.
const commonCDDir = "data/COMMONCD"

// loc35Dir is Location 35's fixed asset directory: the "Dragon Blaster
// Deluxe" glider interlude the real launch path inserts between Scene 114
// and Scene 115 (see agents/scenes/02_DRAGON_BLASTER_DELUXE.MD). Like
// introLocationDir, this is the original game's own hardcoded target, not
// something under active development, so it is not exposed as a flag.
const loc35Dir = "data/LOC35"

// loc37Dir is Location 37's fixed asset directory: the walkable Scene S3
// interlude between intro Scenes 115 and 116 (see agents/scenes/3.MD).
const loc37Dir = "data/LOC37"

// postIntroLandingScene is where the real launch path drops the player once
// its cinematic (Scenes 114/S1/115/116) finishes: Location 1 / Scene 7A
// with previousScene marker 5 (dec(2).c), triggering FUN_004072e0's
// first-return path — see agents/scenes/116_TO_7A_CORRECT_DEC2_RUN_PATH.MD.
const postIntroLandingScene = "7A"

// loc04Dir is Location 4's fixed asset directory: Rodrigo's office interior,
// reached through Scene 7A's 007a_Tuer door (see agents/scenes/7B.MD
// sections 5/9). Like loc35Dir, this is one of the game's fixed original
// directories, not something under active development, so it is not
// exposed as a flag.
const loc04Dir = "data/LOC04"

// loc05Dir is Location 5's fixed asset directory: Loui's office, reached
// through Scene 9's 009_Tuer door (see agents/scenes/9.MD section 9). Like
// loc35Dir, this is one of the game's fixed original directories, not
// something under active development, so it is not exposed as a flag.
const loc05Dir = "data/LOC05"

// loc07Dir is Location 7's fixed asset directory: the canal tunnel reached
// through Scene 46's 046_Kanal (see agents/scenes/46.MD section 4.2). Like
// loc05Dir, this is one of the game's fixed original directories, not
// something under active development, so it is not exposed as a flag.
const loc07Dir = "data/LOC07"

// loc03Dir/loc06Dir/loc31Dir are Scene 8's own three glider-departure
// destinations (agents/scenes/08.MD sections 6-8): the tavern (008_Kneipe),
// the monastery (008_Kloster), and "outside" (008_Raus), respectively. Like
// loc05Dir, these are fixed original directories, not exposed as flags.
const (
	loc02Dir = "data/LOC02"
	loc03Dir = "data/LOC03"
	loc06Dir = "data/LOC06"
	loc10Dir = "data/LOC10"
	loc15Dir = "data/LOC15"
	loc28Dir = "data/LOC28"
	loc29Dir = "data/LOC29"
	loc30Dir = "data/LOC30"
	loc31Dir = "data/LOC31"
)

// playLaunchCinematics runs whichever of the real launch sequence's
// cinematic/interactive phases -- Scene 114, Location 35, Scene 115,
// Location 37 / Scene S3, Scene 116 (see agents/scenes/01_INTRO.MD,
// agents/scenes/115_TRANSITION.MD, agents/scenes/3.MD) -- come at or after
// startPhase, in order, full-screen on r in real time.
// Every phase always plays in full and cannot be skipped outright, but
// pressing SPACE fast-forwards to the next part within a cinematic phase
// (see game.LoadIntroPart1Task's skip parameter). sceneID is the originally
// requested scene (config.ini's init_scene or --scene): if startPhase is
// PhaseIntroPart2, it also picks which of Scenes 115/116 to start at when
// jumping mid-chain (see game.LoadIntroPart2TaskFrom); for PhaseIntro116
// only Scene 116 runs. For any other startPhase it has no further effect
// returns quit=true if the window was closed during playback.
func playLaunchCinematics(r *render.Renderer, audioEngine audio.Engine, paths gamePaths, itemText *text.InventoryText, stretchVideo bool, startPhase game.LaunchPhase, sceneID string, fadeOutMS, fadeInMS int) (quit bool, err error) {
	introScene := game.NewIntroScene()

	idx40, err := assets.NewIndex(paths.Intro, paths.Common, paths.CommonCD)
	if err != nil {
		return false, fmt.Errorf("build intro asset index: %w", err)
	}

	if startPhase <= game.PhaseIntroPart1 {
		skip := new(bool)
		task := game.LoadIntroPart1Task(introScene, idx40, audioEngine, stretchVideo, skip)
		if quit, err := runIntroLoop(r, introScene, task, skip, fadeOutMS, fadeInMS); quit || err != nil {
			return quit, err
		}
		// Location 35 starts its own music/ambient SFX (see
		// LOC35Controller.Enter); nothing must still be playing from Part
		// 1's own cue sheet underneath it.
		audioEngine.StopAll()
	}

	if startPhase <= game.PhaseLoc35 {
		quit, err := playLoc35(r, audioEngine, paths, itemText, stretchVideo, fadeOutMS, fadeInMS)
		// playLoc35 runs its own Session (game.NewSession, not the one
		// TransitionToLocation guards), so its music/ambient SFX/voiceover
		// need the same explicit cleanup on the way out, regardless of how
		// it returned -- otherwise it keeps playing into Part 2.
		audioEngine.StopAll()
		if quit || err != nil {
			return quit, err
		}
	}

	if startPhase <= game.PhaseIntro115 {
		skip115 := new(bool)
		task := game.LoadIntroPart115Task(introScene, idx40, audioEngine, stretchVideo, skip115)
		if quit, err := runIntroLoop(r, introScene, task, skip115, fadeOutMS, fadeInMS); quit || err != nil {
			return quit, err
		}
		audioEngine.StopAll()
	}

	if startPhase <= game.PhaseLoc37 {
		quit, err := playLoc37(r, audioEngine, paths, itemText, stretchVideo, fadeOutMS, fadeInMS)
		audioEngine.StopAll()
		if quit || err != nil {
			return quit, err
		}
	}

	if startPhase <= game.PhaseIntro116 {
		skip := new(bool)
		var task engine.Task
		if startPhase <= game.PhaseLoc37 {
			task = game.LoadIntroPart116Task(introScene, idx40, audioEngine, stretchVideo, skip)
		} else {
			task = game.LoadIntroPart2TaskFrom(introScene, idx40, audioEngine, stretchVideo, skip, sceneID)
		}
		return runIntroLoop(r, introScene, task, skip, fadeOutMS, fadeInMS)
	}

	return false, nil
}

// playLoc37 runs Location 37 / Scene S3 to completion (see game.LOC37Controller):
// the walkable interlude between intro Scenes 115 and 116. It returns
// quit=true if the window was closed during play.
func playLoc37(r *render.Renderer, audioEngine audio.Engine, paths gamePaths, itemText *text.InventoryText, stretchVideo bool, fadeOutMS, fadeInMS int) (quit bool, err error) {
	idx, err := assets.NewIndex(paths.Loc37, paths.Common, paths.CommonCD)
	if err != nil {
		return false, fmt.Errorf("build Location 37 asset index: %w", err)
	}

	session := game.NewSessionWithoutSaveGame(idx, audioEngine, game.LOC37Controller{}, 37)
	session.SetStretchVideo(stretchVideo)
	if err := session.LoadInitialScene(game.Loc37InitialSceneID()); err != nil {
		return false, fmt.Errorf("load Location 37 scene: %w", err)
	}

	ui := &uiState{session: session, idx: idx, itemText: itemText, hoverSlot: -1, dataRoot: filepath.Dir(paths.Common), audioEngine: audioEngine, fadeOutSeconds: float64(fadeOutMS) / 1000, fadeInSeconds: float64(fadeInMS) / 1000}

	return ui.runInteractive(r)
}

// playLoc35 runs the interactive Location 35 glider sequence to completion
// (see game.LOC35Controller): the player selects the Dragon Blaster Deluxe
// (granted automatically on entry) to proceed. Per agents/scenes/S1.MD
// section 9 ("The toolbar is visible during Location 35"), the inventory
// overlay starts open rather than requiring the "I" key -- it can still be
// toggled normally from there. It returns quit=true if the window was
// closed during play.
func playLoc35(r *render.Renderer, audioEngine audio.Engine, paths gamePaths, itemText *text.InventoryText, stretchVideo bool, fadeOutMS, fadeInMS int) (quit bool, err error) {
	idx, err := assets.NewIndex(paths.Loc35, paths.Common, paths.CommonCD)
	if err != nil {
		return false, fmt.Errorf("build Location 35 asset index: %w", err)
	}

	session := game.NewSessionWithoutSaveGame(idx, audioEngine, game.LOC35Controller{}, 35)
	session.SetStretchVideo(stretchVideo)
	if err := session.LoadInitialScene("S1"); err != nil {
		return false, fmt.Errorf("load Location 35 scene: %w", err)
	}

	ui := &uiState{session: session, idx: idx, itemText: itemText, hoverSlot: -1, showInventory: true, dataRoot: filepath.Dir(paths.Common), audioEngine: audioEngine, fadeOutSeconds: float64(fadeOutMS) / 1000, fadeInSeconds: float64(fadeInMS) / 1000}

	return ui.runInteractive(r)
}

// runIntroLoop drives task (a *videoTask-driving Sequence built by
// game.LoadIntroPart1Task/LoadIntroPart2Task et al.) against scene in real
// time until it completes, rendering each frame. Pressing SPACE
// (non-repeat) sets *skip, which task interprets as "fast-forward to the
// next part" (see those functions' skip parameter); skip must be the exact
// pointer given to whichever Load*Task built task. It returns quit=true if
// the window was closed or Escape was pressed, matching uiState.
// runInteractive's own Escape-quits-the-application behavior -- video
// playback (cinematics, Location 35's own runIntroLoop-driven parts) must
// be quittable the same way as ordinary gameplay.
func runIntroLoop(r *render.Renderer, scene *engine.Scene, task engine.Task, skip *bool, fadeOutMS, fadeInMS int) (quit bool, err error) {
	var accumulator float64
	lastTicks := sdl.GetTicksNS()
	introStart := lastTicks

	for {
		var event sdl.Event
		for sdl.PollEvent(&event) {
			switch event.Type() {
			case sdl.EventQuit:
				return true, nil
			case sdl.EventKeyUp:
				if event.Key().Scancode == sdl.Scancode8 && !event.Key().Repeat {
					screenRecording.toggleRecording()
				}
			case sdl.EventKeyDown:
				switch event.Key().Scancode {
				case sdl.ScancodeEscape:
					return true, nil
				case sdl.ScancodeSpace:
					if !event.Key().Repeat {
						*skip = true
					}
				}
			}
		}

		now := sdl.GetTicksNS()
		frameTime := float64(now-lastTicks) / 1e9
		lastTicks = now
		accumulator += min(frameTime, maxFrameTime)

		done := false
		for accumulator >= fixedTimestep {
			if task.Update(fixedTimestep) {
				done = true
			}
			accumulator -= fixedTimestep
		}

		if err := r.DrawScene(scene); err != nil {
			return false, fmt.Errorf("draw intro scene: %w", err)
		}
		r.DrawDebugArea(scene.ID, 40)
		if fadeInMS > 0 {
			progress := float64(now-introStart) / (float64(fadeInMS) * 1e6)
			r.DrawSceneFade(1 - progress)
		}
		screenRecording.captureRecordingFrame(r, frameTime)
		r.Present()

		if done {
			if err := fadeSceneToBlack(r, scene, float64(fadeOutMS)/1000); err != nil {
				return false, err
			}
			return false, nil
		}
	}
}

func fadeSceneToBlack(r *render.Renderer, scene *engine.Scene, seconds float64) error {
	if seconds <= 0 {
		return nil
	}
	start := sdl.GetTicksNS()
	last := start
	for {
		now := sdl.GetTicksNS()
		progress := float64(now-start) / (seconds * 1e9)
		if progress > 1 {
			progress = 1
		}
		if err := r.DrawScene(scene); err != nil {
			return err
		}
		r.DrawSceneFade(progress)
		screenRecording.captureRecordingFrame(r, float64(now-last)/1e9)
		r.Present()
		last = now
		if progress >= 1 {
			break
		}
		time.Sleep(8 * time.Millisecond)
	}
	return nil
}

// drainSession flushes Immediate Enter setup (FreezeLayer, PlaceActor,
// HideActor, starting a video) so a --click/--speak/--screenshot is not
// swallowed by a one-tick lock. It must not play a blocking cinematic,
// walk, or speech through to completion — doing that silently consumed
// Scene 116's ReturnHomeCam before any frame was presented (see
// agents/scenes/116_TO_7A_CORRECT_DEC2_RUN_PATH.MD section 3). After an
// Update that leaves the session still locked, a real timed action owns the
// lock and belongs to the render loop.
func drainSession(session *game.Session) {
	const maxSteps = 8
	for i := 0; i < maxSteps && session.Locked(); i++ {
		session.Update(fixedTimestep)
		if session.Locked() {
			return
		}
	}
}

// uiState holds presentation-layer state that sits outside the gameplay
// session: inventory icon slots/animation and hover tracking. All
// gameplay orchestration (scenes, tasks, flags) lives in *game.Session.
type menuPage int

const (
	menuPageMain menuPage = iota
	menuPageOptions
	menuPageGame
)

type uiState struct {
	session            *game.Session
	fadeOutSeconds     float64
	fadeInSeconds      float64
	fadePhase          int
	fadeElapsed        float64
	fadeSnapshot       *sdl.Texture
	fadeDisplayedScene *engine.Scene
	idx                *assets.Index
	itemText           *text.InventoryText

	showInventory  bool
	inventorySlots []render.InventorySlot
	hoverSlot      int

	recorder    *recorder.Recorder
	recordAccum float64

	screenshotPending bool
	screenshotFlash   float64

	dataRoot        string
	saveRoot        string
	audioEngine     audio.Engine
	newGameScene    string
	menuOpen        bool
	menuTicks       int
	menuPage        menuPage
	menuLayers      map[string]*engine.Layer
	menuAreas       map[string]*szn.AreaDef
	menuSlot        int
	menuSlotName    [9]string
	menuSubtitle    bool
	menuInfo        int
	menuMusic       int
	menuEffects     int
	menuSpeech      int
	menuDrag        string
	menuQuit        bool
	menuNewGame     bool
	menuExit        bool
	menuRestart     bool
	menuLanguage    string
	menuEditingName bool
	menuEditName    string
	menuConfirmDown bool
	menuSaveError   string
}

type menuStrings struct {
	empty          string
	newGameConfirm string
	quitConfirm    string
	yes            string
	no             string
	namePrompt     string
	nameHelp       string
}

func menuStringsForLanguage(lang string) menuStrings {
	switch strings.ToLower(lang) {
	case "ger", "deu", "de":
		return menuStrings{empty: "Leer...", newGameConfirm: "Wollen Sie wirklich ein neues\nSpiel starten?", quitConfirm: "Wollen Sie das Spiel wirklich\nverlassen?", yes: "Ja", no: "Nein", namePrompt: "Name des Spielstands:", nameHelp: "Enter: Speichern   Esc: Abbrechen"}
	case "fre", "fra", "fr":
		return menuStrings{empty: "Vide...", newGameConfirm: "Voulez-vous vraiment commencer\nune nouvelle partie ?", quitConfirm: "Voulez-vous vraiment quitter\nle jeu ?", yes: "Oui", no: "Non", namePrompt: "Nom de la sauvegarde :", nameHelp: "Enter: Sauver   Esc: Annuler"}
	case "spa", "es":
		return menuStrings{empty: "Vacio...", newGameConfirm: "Desea iniciar una partida\nnueva?", quitConfirm: "Desea salir del juego?", yes: "Si", no: "No", namePrompt: "Nombre de la partida:", nameHelp: "Enter: Guardar   Esc: Cancelar"}
	case "ita", "it":
		return menuStrings{empty: "Vuoto...", newGameConfirm: "Vuoi davvero iniziare una\nnuova partita?", quitConfirm: "Vuoi davvero uscire dal gioco?", yes: "Si", no: "No", namePrompt: "Nome salvataggio:", nameHelp: "Enter: Salva   Esc: Annulla"}
	default:
		return menuStrings{empty: "Empty...", newGameConfirm: "Do you really want to start\na new game?", quitConfirm: "Do you really want to quit\nthe game?", yes: "Yes", no: "No", namePrompt: "Save game name:", nameHelp: "Enter: Save   Esc: Cancel"}
	}
}

func (u *uiState) menuText() menuStrings {
	return menuStringsForLanguage(u.menuLanguage)
}

func findMenuDir(dataRoot string) (string, error) {
	entries, err := os.ReadDir(dataRoot)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.EqualFold(entry.Name(), "menu") {
			return filepath.Join(dataRoot, entry.Name()), nil
		}
	}
	return "", fmt.Errorf("menu directory not found under %q", dataRoot)
}

func loadMenuDefinitions(menuDir, dataRoot string) (map[string]*engine.Layer, map[string]*szn.AreaDef, error) {
	menuIdx, err := assets.NewIndex(menuDir)
	if err != nil {
		return nil, nil, err
	}
	dataIdx, err := assets.NewIndex(dataRoot)
	if err != nil {
		return nil, nil, err
	}
	layers := map[string]*engine.Layer{}
	areas := map[string]*szn.AreaDef{}
	for _, key := range menuIdx.Keys() {
		if !strings.EqualFold(filepath.Ext(key), ".szn") {
			continue
		}
		path, err := menuIdx.Resolve(key)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		def, err := szn.Load(path, data)
		if err != nil {
			continue
		}
		for name, area := range def.Areas {
			if area != nil {
				areas[strings.ToLower(name)] = area
			}
		}
		for name, layerDef := range def.Layers {
			if layerDef == nil {
				continue
			}
			keyName := strings.ToLower(name)
			if _, ok := layers[keyName]; ok {
				continue
			}
			source, loadErr := engine.LoadSpriteSource(menuIdx, layerDef.Filename)
			if loadErr != nil {
				source, loadErr = engine.LoadSpriteSource(dataIdx, layerDef.Filename)
			}
			if loadErr != nil {
				continue
			}
			zoom := 100
			if layerDef.ZoomVal != nil {
				zoom = *layerDef.ZoomVal
			}
			_, colorKeyed := source.(engine.ColorKeySource)
			layers[keyName] = &engine.Layer{ID: name, Source: source, X: layerDef.X, Y: layerDef.Y, Zoom: zoom, ColorKeyed: colorKeyed, Visible: true}
		}
	}
	for _, required := range []string{"Menu_MainMenu", "Menu_RightMenu"} {
		if layers[strings.ToLower(required)] == nil {
			return nil, nil, fmt.Errorf("menu layer %q not found in %q SZN definitions", required, menuDir)
		}
	}
	return layers, areas, nil
}

func (u *uiState) menuLayer(name string) *engine.Layer {
	return u.menuLayers[strings.ToLower(name)]
}

func (u *uiState) menuArea(name string) *szn.AreaDef {
	return u.menuAreas[strings.ToLower(name)]
}

func (u *uiState) loadMainMenu() error {
	if u.menuLayers != nil {
		return nil
	}
	menuDir, err := findMenuDir(u.dataRoot)
	if err != nil {
		return err
	}
	u.menuLayers, u.menuAreas, err = loadMenuDefinitions(menuDir, u.dataRoot)
	if err != nil {
		return err
	}
	u.menuSubtitle = true
	u.menuInfo = 50
	u.menuMusic = 100
	u.menuEffects = 100
	u.menuSpeech = 100
	u.refreshMenuSlots()
	return nil
}

func (u *uiState) ensureSaveRoot() error {
	if u.saveRoot != "" {
		return os.MkdirAll(u.saveRoot, 0o755)
	}
	root, err := binarySaveGameDir()
	if err != nil {
		return err
	}
	u.saveRoot = root
	return nil
}

func (u *uiState) refreshMenuSlots() {
	if err := u.ensureSaveRoot(); err != nil {
		log.Printf("savegame: %v", err)
	}
	copy := u.menuText()
	for i := 0; i < len(u.menuSlotName); i++ {
		u.menuSlotName[i] = copy.empty
		if u.saveRoot == "" {
			continue
		}
		path := filepath.Join(u.saveRoot, fmt.Sprintf("SaveGame%02d.rah", i+1))
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		var version uint32
		var raw [30]byte
		if err := binary.Read(f, binary.LittleEndian, &version); err == nil && version == 1 {
			if _, err := io.ReadFull(f, raw[:]); err == nil {
				name := strings.TrimSpace(strings.TrimRight(string(raw[:]), "\x00"))
				if name != "" {
					u.menuSlotName[i] = name
				}
			}
		}
		f.Close()
	}
}

func (u *uiState) toggleMainMenu() {
	if u.menuOpen {
		u.menuOpen = false
		u.menuDrag = ""
		u.menuNewGame = false
		u.menuQuit = false
		u.menuEditingName = false
		u.menuEditName = ""
		return
	}
	if err := u.loadMainMenu(); err != nil {
		log.Printf("menu: %v", err)
		return
	}
	u.showInventory = false
	u.hoverSlot = -1
	u.menuTicks = 0
	u.menuPage = menuPageOptions
	u.menuDrag = ""
	u.menuNewGame = false
	u.menuQuit = false
	u.menuEditingName = false
	u.menuEditName = ""
	u.menuOpen = true
	u.refreshMenuSlots()
}

func pointInArea(area *szn.AreaDef, x, y float32) bool {
	if area == nil {
		return false
	}
	minX, maxX := area.X1, area.X2
	minY, maxY := area.Y1, area.Y2
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	return x >= float32(minX) && x <= float32(maxX) && y >= float32(minY) && y <= float32(maxY)
}

func pointInLayer(layer *engine.Layer, x, y float32) bool {
	if layer == nil || layer.Source == nil {
		return false
	}
	zoom := layer.Zoom
	if zoom == 0 {
		zoom = 100
	}
	w := layer.Source.Width() * zoom / 100
	h := layer.Source.Height() * zoom / 100
	return x >= float32(layer.X) && x <= float32(layer.X+w) && y >= float32(layer.Y) && y <= float32(layer.Y+h)
}

func (u *uiState) setMenuSlider(name string, x float32) {
	value := int((x - 490) * 100 / 52)
	if value < 0 {
		value = 0
	}
	if value > 100 {
		value = 100
	}
	switch name {
	case "info":
		u.menuInfo = value
	case "music":
		u.menuMusic = value
		if u.audioEngine != nil {
			u.audioEngine.SetCategoryVolume(audio.CategoryMusic, float64(value)/100)
		}
	case "effects":
		u.menuEffects = value
		if u.audioEngine != nil {
			u.audioEngine.SetCategoryVolume(audio.CategorySFX, float64(value)/100)
		}
	case "speech":
		u.menuSpeech = value
		if u.audioEngine != nil {
			u.audioEngine.SetCategoryVolume(audio.CategorySpeech, float64(value)/100)
		}
	}
}

func (u *uiState) saveSlotPath(slot int) string {
	if u.saveRoot == "" {
		return ""
	}
	return filepath.Join(u.saveRoot, fmt.Sprintf("SaveGame%02d.rah", slot+1))
}

func (u *uiState) menuSave() {
	copy := u.menuText()
	name := strings.TrimSpace(u.menuSlotName[u.menuSlot])
	if name == "" || name == copy.empty {
		name = fmt.Sprintf("Game %d", u.menuSlot+1)
	}
	if len(name) > 29 {
		name = name[:29]
	}
	u.menuEditName = name
	u.menuSaveError = ""
	u.menuEditingName = true
}

func (u *uiState) confirmMenuSave() {
	if !u.menuEditingName {
		return
	}
	if err := u.ensureSaveRoot(); err != nil {
		u.menuSaveError = fmt.Sprintf("Save location unavailable: %v", err)
		log.Printf("savegame: %s", u.menuSaveError)
		return
	}
	path := u.saveSlotPath(u.menuSlot)
	name := strings.TrimSpace(u.menuEditName)
	if name == "" {
		name = fmt.Sprintf("Game %d", u.menuSlot+1)
	}
	log.Printf("savegame: saving slot %d, name %q, file %q", u.menuSlot+1, name, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		u.menuSaveError = fmt.Sprintf("Save failed: %v", err)
		log.Printf("savegame: %s", u.menuSaveError)
		return
	}
	if err := u.session.SaveGameToNamed(path, name); err != nil {
		u.menuSaveError = fmt.Sprintf("Save failed: %v", err)
		log.Printf("savegame: %s", u.menuSaveError)
		return
	}
	log.Printf("savegame: saved slot %d as %q to %s", u.menuSlot+1, name, path)
	u.menuEditingName = false
	u.menuEditName = ""
	u.menuSaveError = ""
	u.menuOpen = false
	u.menuDrag = ""
	u.refreshMenuSlots()
}

func (u *uiState) cancelMenuSave() {
	u.menuEditingName = false
	u.menuEditName = ""
	u.menuSaveError = ""
}

func menuNameRune(scancode int32, shifted bool) (byte, bool) {
	if scancode >= int32(sdl.ScancodeA) && scancode <= int32(sdl.ScancodeZ) {
		c := byte('a' + int(scancode-int32(sdl.ScancodeA)))
		if shifted {
			c -= 'a' - 'A'
		}
		return c, true
	}
	switch scancode {
	case int32(sdl.Scancode0):
		return '0', true
	case int32(sdl.Scancode1):
		return '1', true
	case int32(sdl.Scancode2):
		return '2', true
	case int32(sdl.Scancode3):
		return '3', true
	case int32(sdl.Scancode4):
		return '4', true
	case int32(sdl.Scancode5):
		return '5', true
	case int32(sdl.Scancode6):
		return '6', true
	case int32(sdl.Scancode7):
		return '7', true
	case int32(sdl.Scancode8):
		return '8', true
	case int32(sdl.Scancode9):
		return '9', true
	case int32(sdl.ScancodeSpace):
		return ' ', true
	}
	return 0, false
}

func menuConfirmKey(scancode int32) bool {
	switch sdl.Scancode(scancode) {
	case sdl.ScancodeReturn, sdl.ScancodeKpEnter, sdl.ScancodeReturn2:
		return true
	}
	return false
}

func menuConfirmEvent(key sdl.KeyboardEvent) bool {
	if menuConfirmKey(int32(key.Scancode)) {
		return true
	}
	switch key.Key {
	case sdl.KeycodeReturn, sdl.KeycodeKpEnter, sdl.KeycodeReturn2:
		return true
	}
	resolved := sdl.GetKeyFromScancode(key.Scancode, key.Mod, true)
	switch resolved {
	case sdl.KeycodeReturn, sdl.KeycodeKpEnter, sdl.KeycodeReturn2:
		return true
	}
	switch strings.ToLower(sdl.GetScancodeName(key.Scancode)) {
	case "return", "keypad enter", "return 2":
		return true
	}
	return false
}

func menuConfirmKeyboardState() bool {
	state := sdl.GetKeyboardState()
	mod := sdl.GetModState()
	for index, down := range state {
		if !down {
			continue
		}
		scancode := sdl.Scancode(index)
		key := sdl.GetKeyFromScancode(scancode, mod, true)
		switch key {
		case sdl.KeycodeReturn, sdl.KeycodeKpEnter, sdl.KeycodeReturn2:
			return true
		}
		switch strings.ToLower(sdl.GetScancodeName(scancode)) {
		case "return", "keypad enter", "return 2":
			return true
		}
	}
	return false
}

func (u *uiState) handleMenuNameKey(scancode int32, shifted bool) bool {
	if !u.menuEditingName {
		return false
	}
	if menuConfirmKey(scancode) {
		u.confirmMenuSave()
		return true
	}
	switch scancode {
	case int32(sdl.ScancodeEscape):
		u.cancelMenuSave()
		return true
	case int32(sdl.ScancodeBackspace):
		if len(u.menuEditName) > 0 {
			u.menuEditName = u.menuEditName[:len(u.menuEditName)-1]
		}
		return true
	}
	if len(u.menuEditName) >= 29 {
		return true
	}
	if c, ok := menuNameRune(scancode, shifted); ok {
		u.menuEditName += string(c)
	}
	return true
}

func (u *uiState) handleMenuKey(scancode int32) bool {
	if !u.menuOpen || u.menuEditingName {
		return false
	}
	if u.menuNewGame {
		if menuConfirmKey(scancode) {
			u.menuNewGame = false
			u.menuNew()
			return true
		}
		if scancode == int32(sdl.ScancodeEscape) {
			u.menuNewGame = false
			return true
		}
	}
	if u.menuQuit {
		if menuConfirmKey(scancode) {
			u.menuQuit = false
			u.menuExit = true
			return true
		}
		if scancode == int32(sdl.ScancodeEscape) {
			u.menuQuit = false
			return true
		}
	}
	return false
}

func (u *uiState) menuLoad() {
	if err := u.ensureSaveRoot(); err != nil {
		log.Printf("loadgame: %v", err)
		return
	}
	path := u.saveSlotPath(u.menuSlot)
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	if err := u.session.LoadGameFrom(path); err != nil {
		log.Printf("loadgame: %v", err)
		return
	}
	u.menuOpen = false
	u.menuDrag = ""
	u.inventorySlots = nil
	u.syncInventorySlots()
}

func (u *uiState) menuNew() {
	log.Printf("new game: restarting the full launch sequence at scene 114")
	u.menuOpen = false
	u.menuDrag = ""
	u.menuNewGame = false
	u.menuQuit = false
	u.menuEditingName = false
	u.menuEditName = ""
	u.menuRestart = true
}

func (u *uiState) handleMenuClick(x, y float32) {
	if u.menuEditingName || u.menuTicks < 5 {
		return
	}
	if pointInArea(u.menuArea("Optionen"), x, y) {
		u.menuPage = menuPageOptions
		return
	}
	if pointInArea(u.menuArea("Spielstand"), x, y) {
		u.menuPage = menuPageGame
		u.refreshMenuSlots()
		return
	}
	if pointInArea(u.menuArea("NeuesSpiel"), x, y) {
		u.menuNewGame = true
		return
	}
	if pointInArea(u.menuArea("Beenden"), x, y) {
		u.menuQuit = true
		return
	}
	if u.menuPage == menuPageOptions {
		if pointInLayer(u.menuLayer("Menu_ButtonOn"), x, y) || pointInLayer(u.menuLayer("Menu_ButtonOff"), x, y) || pointInLayer(u.menuLayer("Menu_Untertitel"), x, y) {
			u.menuSubtitle = !u.menuSubtitle
			return
		}
		for _, slider := range []struct {
			name string
			back string
		}{
			{"info", "Menu_ReglerBack_InfoText"},
			{"music", "Menu_ReglerBack_Musik"},
			{"effects", "Menu_ReglerBack_Effekte"},
			{"speech", "Menu_ReglerBack_Sprache"},
		} {
			if pointInLayer(u.menuLayer(slider.back), x, y) {
				u.menuDrag = slider.name
				u.setMenuSlider(slider.name, x)
				return
			}
		}
		return
	}
	if u.menuPage == menuPageGame {
		for i := 0; i < 9; i++ {
			if pointInArea(u.menuArea(fmt.Sprintf("File%d", i+1)), x, y) {
				u.menuSlot = i
				return
			}
		}
		if pointInLayer(u.menuLayer("Menu_SpielLaden"), x, y) {
			u.menuLoad()
			return
		}
		if pointInLayer(u.menuLayer("Menu_SpielSpeichern"), x, y) {
			u.menuSave()
		}
	}
}

func (u *uiState) handleMenuMove(x, y float32) {
	if u.menuOpen && u.menuDrag != "" {
		u.setMenuSlider(u.menuDrag, x)
	}
}

func (u *uiState) handleMenuRelease() {
	u.menuDrag = ""
}

var screenRecording uiState

// recordingFPS is the frame rate recording.mp4 is captured and muxed at.
const recordingFPS = 30

// recordingPath is where the "8" key toggle always saves to, per the
// project-root requirement.
const recordingPath = "recording.mp4"

// toggleRecording starts or stops the "8" key screen recording. Stopping
// finalizes recording.mp4; starting always begins a fresh recording,
// overwriting any previous one at the same path.
func (u *uiState) toggleRecording() {
	if screenRecording.recorder != nil {
		if err := screenRecording.recorder.Close(); err != nil {
			log.Printf("recording: %v", err)
		} else {
			log.Printf("recording: saved %s", recordingPath)
		}
		screenRecording.recorder = nil
		return
	}

	rec, err := recorder.New(recordingPath, recordingFPS)
	if err != nil {
		log.Printf("recording: %v", err)
		return
	}

	screenRecording.recorder = rec
	screenRecording.recordAccum = 0
	log.Printf("recording: started, saving to %s", recordingPath)
}

// captureRecordingFrame draws the recording indicator (so the saved video
// itself shows it was on) and, once enough real time has passed for
// recordingFPS, appends the current canvas as the next frame. Called after
// the rest of the scene/UI has been drawn but before Present, per
// Renderer.DrawRecordingIndicator's contract.
func (u *uiState) captureRecordingFrame(r *render.Renderer, frameTime float64) {
	if screenRecording.recorder == nil {
		return
	}

	r.DrawRecordingIndicator()

	const recordingStep = 1.0 / recordingFPS
	screenRecording.recordAccum += min(frameTime, maxFrameTime)
	if screenRecording.recordAccum < recordingStep {
		return
	}
	screenRecording.recordAccum -= recordingStep

	img, err := r.CaptureRGBA()
	if err != nil {
		log.Printf("recording: capture frame: %v", err)
		return
	}
	if err := screenRecording.recorder.AddFrame(img); err != nil {
		log.Printf("recording: %v", err)
	}
}

// screenshotPath is where the "0" key screenshot always saves to: the
// project root, alongside recording.mp4, per the same project-root
// requirement -- overwriting any previous screenshot at the same path.
const screenshotPath = "recording.png"

// screenshotFlashSeconds is how long DrawScreenshotIndicator stays on
// screen after each "0" key capture before disappearing automatically.
const screenshotFlashSeconds = 1.0

// captureScreenshotIfRequested saves the current canvas to screenshotPath
// if the "0" key was pressed this frame (see runInteractive), then starts
// the on-screen flash timer. Called right after the rest of the scene/UI
// has been drawn but before anything else (recording indicator, screenshot
// indicator) is drawn over it, so the saved PNG is a clean capture with
// neither indicator baked in.
func (u *uiState) captureScreenshotIfRequested(r *render.Renderer) {
	if !u.screenshotPending {
		return
	}
	u.screenshotPending = false

	if err := r.SavePNG(screenshotPath); err != nil {
		log.Printf("screenshot: %v", err)
		return
	}
	log.Printf("screenshot: saved %s", screenshotPath)
	u.screenshotFlash = screenshotFlashSeconds
}

func (u *uiState) giveItem(id int) error {
	item, err := engine.LoadInventoryItem(u.idx, u.itemText, id)
	if err != nil {
		return err
	}

	u.session.State().AddItem(id)
	u.inventorySlots = append(u.inventorySlots, render.NewInventorySlot(item))

	return nil
}

func (u *uiState) releaseFadeSnapshot() {
	render.DestroyFadeSnapshot(u.fadeSnapshot)
	u.fadeSnapshot = nil
}

func (u *uiState) update(dt float64) {
	if u.fadePhase == 1 {
		u.fadeElapsed += dt
		if u.fadeElapsed >= u.fadeOutSeconds {
			u.fadePhase = 2
			u.fadeElapsed = 0
			u.releaseFadeSnapshot()
		}
		return
	}
	if u.fadePhase == 2 {
		u.fadeElapsed += dt
		if u.fadeElapsed >= u.fadeInSeconds {
			u.fadePhase = 0
			u.fadeElapsed = 0
		}
		u.session.Update(dt)
		u.syncInventorySlots()
		for _, slot := range u.inventorySlots {
			slot.Anim.Advance(dt)
		}
		return
	}
	if u.menuOpen {
		if u.menuTicks < 5 {
			u.menuTicks++
		}
		return
	}
	u.session.Update(dt)
	u.syncInventorySlots()

	for _, slot := range u.inventorySlots {
		slot.Anim.Advance(dt)
	}
}

// syncInventorySlots adds a render.InventorySlot for every item in the
// session's persistent inventory that doesn't have one yet -- not just
// items given via --give, but any a Controller granted directly (e.g.
// LOC35Controller.Enter's ctx.AddItem(ItemDragonBlasterDeluxe)), so the
// inventory overlay actually reflects Session.State().Inventory rather than
// only ever showing what --give listed. A missing icon/text is logged and
// skipped rather than aborting the session over one bad asset.
func (u *uiState) syncInventorySlots() {
	have := make(map[int]bool, len(u.inventorySlots))
	for _, slot := range u.inventorySlots {
		have[slot.Item.ID] = true
	}

	for _, id := range u.session.State().Inventory {
		if have[id] {
			continue
		}
		if err := u.giveItem(id); err != nil {
			log.Printf("game: sync inventory item %d: %v", id, err)
		}
	}
}

func (u *uiState) drawMenuLayer(r *render.Renderer, name string, x int) error {
	layer := u.menuLayer(name)
	if layer == nil {
		return nil
	}
	if x == -10000 {
		x = layer.X
	}
	return r.DrawOverlayLayer(layer, x)
}

func (u *uiState) drawMenu(r *render.Renderer) error {
	mainX := -250 + (300*u.menuTicks)/5
	rightX := 620 - (320*u.menuTicks)/5
	if err := u.drawMenuLayer(r, "Menu_MainMenu", mainX); err != nil {
		return err
	}
	if err := u.drawMenuLayer(r, "Menu_RightMenu", rightX); err != nil {
		return err
	}
	if u.menuTicks < 5 {
		return nil
	}
	copy := u.menuText()
	if u.menuEditingName {
		r.DrawMenuText(copy.namePrompt, 330, 205)
		r.DrawMenuSelection(325, 235, 555, 255)
		r.DrawMenuText(u.menuEditName+"_", 330, 241)
		r.DrawMenuText(copy.nameHelp, 330, 275)
		if u.menuSaveError != "" {
			r.DrawMenuText(u.menuSaveError, 330, 300)
		}
		return nil
	}
	if u.menuNewGame || u.menuQuit {
		message := copy.newGameConfirm
		if u.menuQuit {
			message = copy.quitConfirm
		}
		mx, my := r.MenuPointerLogical()
		r.DrawMenuConfirmDialog(message, copy.yes, copy.no, mx, my)
		return nil
	}
	switch u.menuPage {
	case menuPageOptions:
		for _, name := range []string{
			"Menu_OptHead",
			"Menu_Untertitel",
			"Menu_InfoText",
			"Menu_Musik",
			"Menu_Effekte",
			"Menu_Sprache",
			"Menu_ReglerBack_InfoText",
			"Menu_ReglerBack_Musik",
			"Menu_ReglerBack_Effekte",
			"Menu_ReglerBack_Sprache",
		} {
			if err := u.drawMenuLayer(r, name, -10000); err != nil {
				return err
			}
		}
		button := "Menu_ButtonOff"
		if u.menuSubtitle {
			button = "Menu_ButtonOn"
		}
		if err := u.drawMenuLayer(r, button, -10000); err != nil {
			return err
		}
		for _, slider := range []struct {
			name  string
			value int
		}{
			{"Menu_Regler_InfoText", u.menuInfo},
			{"Menu_Regler_Musik", u.menuMusic},
			{"Menu_Regler_Effekte", u.menuEffects},
			{"Menu_Regler_Sprache", u.menuSpeech},
		} {
			if err := u.drawMenuLayer(r, slider.name, 490+(52*slider.value)/100); err != nil {
				return err
			}
		}
	case menuPageGame:
		if err := u.drawMenuLayer(r, "Menu_SpielLaden", -10000); err != nil {
			return err
		}
		if err := u.drawMenuLayer(r, "Menu_SpielSpeichern", -10000); err != nil {
			return err
		}
		for i := 0; i < 9; i++ {
			area := u.menuArea(fmt.Sprintf("File%d", i+1))
			if area == nil {
				continue
			}
			if i == u.menuSlot {
				r.DrawMenuSelection(area.X1, area.Y1, area.X2, area.Y2)
			}
			r.DrawMenuText(u.menuSlotName[i], float32(area.X1+3), float32(area.Y1+3))
		}
	}
	return nil
}

func (u *uiState) draw(r *render.Renderer) error {
	currentScene := u.session.Scene()
	if u.fadePhase == 0 && u.fadeDisplayedScene != nil && currentScene != u.fadeDisplayedScene && (u.fadeOutSeconds > 0 || u.fadeInSeconds > 0) {
		u.releaseFadeSnapshot()
		if u.fadeOutSeconds > 0 {
			if snap, err := r.SnapshotLogicalFrame(); err != nil {
				log.Printf("fade: snapshot: %v", err)
			} else {
				u.fadeSnapshot = snap
			}
			u.fadePhase = 1
		} else {
			u.fadePhase = 2
		}
		u.fadeElapsed = 0
	}
	u.fadeDisplayedScene = currentScene
	if u.fadePhase == 1 {
		if err := r.DrawFadeSnapshot(u.fadeSnapshot); err != nil {
			return err
		}
		if u.fadeOutSeconds > 0 {
			r.DrawSceneFade(u.fadeElapsed / u.fadeOutSeconds)
		}
		return nil
	}
	if err := r.DrawScene(u.session.Scene()); err != nil {
		return err
	}

	if subtitle := u.session.CurrentSubtitle(); subtitle != "" && (u.menuLayers == nil || u.menuSubtitle) {
		r.DrawSubtitle(subtitle)
	}

	if u.showInventory {
		if err := r.DrawInventory(u.inventorySlots, u.hoverSlot); err != nil {
			return err
		}
	}

	if u.menuOpen {
		if err := u.drawMenu(r); err != nil {
			return err
		}
	}

	state := u.session.State()
	r.DrawDebugArea(state.Scene, state.Location)
	if u.fadePhase == 2 && u.fadeInSeconds > 0 {
		r.DrawSceneFade(1 - u.fadeElapsed/u.fadeInSeconds)
	}

	return nil
}

// handleClick routes a logical-space click to either the inventory overlay
// (when open, per agents/GAMEPLAY.md "Inventory UI" pausing world
// interaction) or the gameplay session.
func (u *uiState) handleClick(x, y float32) {
	if u.menuOpen {
		if u.menuEditingName {
			if x >= 320 && x <= 550 && y >= 265 && y <= 305 {
				u.confirmMenuSave()
			}
			return
		}
		if u.menuNewGame || u.menuQuit {
			switch render.MenuConfirmHitTest(x, y) {
			case render.MenuConfirmButtonYes:
				if u.menuNewGame {
					u.menuNewGame = false
					u.menuNew()
				} else {
					u.menuQuit = false
					u.menuExit = true
				}
			case render.MenuConfirmButtonNo:
				u.menuNewGame = false
				u.menuQuit = false
			}
			return
		}
		u.handleMenuClick(x, y)
		return
	}
	if u.showInventory {
		if i := render.HitTestInventory(u.inventorySlots, x, y); i >= 0 {
			u.session.SelectItem(u.inventorySlots[i].Item.ID)
			log.Printf("selected inventory item %q", u.inventorySlots[i].Item.Name)
			u.showInventory = false
		}
		return
	}

	if y >= render.SceneHeight {
		return
	}

	u.session.HandleClick(x, y)
}

func (u *uiState) handleMouseMove(x, y float32) {
	if u.menuOpen {
		u.handleMenuMove(x, y)
		return
	}
	if u.showInventory {
		u.hoverSlot = render.HitTestInventory(u.inventorySlots, x, y)
	}
}

// maxFrameTime caps how much real elapsed time a single rendered frame can
// feed into the accumulator, so a debugger pause, window drag, or other
// stall doesn't cause a burst of catch-up simulation steps on the next
// frame (the classic "spiral of death").
const maxFrameTime = 0.25

// runInteractive drives the session (mouse/keyboard input, fixed-timestep
// update, draw) until the window is closed or Escape is pressed (quit=true
// either way) or -- see Session.Done -- the session's own Controller
// signals its location is finished (quit=false; e.g. LOC35Controller
// handing off to Scene 115, see cmd/rah's playLoc35). The top-level game
// session set up by run() never sets Done, so for it this always ends via
// quit.
func (u *uiState) runInteractive(r *render.Renderer) (quit bool, err error) {
	running := true
	if u.fadeInSeconds > 0 {
		u.fadePhase = 2
		u.fadeElapsed = 0
	}

	// The render loop is not rate-limited by SDL (no vsync is configured,
	// and even if it were, refresh rates vary across displays), so it can
	// run at any speed. Simulation must therefore be driven by an
	// accumulator over real elapsed time and stepped at a fixed 60Hz, per
	// agents/IMPLEMENTATION.md "Main loop": rendering as fast as possible
	// while gameplay/animation always advances at the same rate regardless
	// of how many (or few) frames get drawn per second.
	var accumulator float64
	lastTicks := sdl.GetTicksNS()

	for running {
		var event sdl.Event
		for sdl.PollEvent(&event) {
			switch event.Type() {
			case sdl.EventQuit:
				running = false
				quit = true

			case sdl.EventKeyDown:
				key := event.Key()
				log.Printf("keyboard keydown: scancode=%d scancode_name=%q keycode=%d mod=0x%X repeat=%v resolved_keycode=%d menu_open=%v menu_editing_name=%v", int32(key.Scancode), sdl.GetScancodeName(key.Scancode), int32(key.Key), uint32(key.Mod), key.Repeat, int32(sdl.GetKeyFromScancode(key.Scancode, key.Mod, true)), u.menuOpen, u.menuEditingName)
				if u.menuOpen && u.menuEditingName {
					if int32(key.Scancode) == 40 || int32(key.Scancode) == 88 || int32(key.Key) == 13 {
						log.Printf("savegame: Return detected while editing slot %d", u.menuSlot)
						u.confirmMenuSave()
						continue
					}
					if menuConfirmEvent(key) {
						u.confirmMenuSave()
						continue
					}
					shifted := uint32(key.Mod)&0x3 != 0
					u.handleMenuNameKey(int32(key.Scancode), shifted)
					continue
				}
				if u.handleMenuKey(int32(key.Scancode)) {
					continue
				}
				switch key.Scancode {
				case sdl.ScancodeEscape:
					if !key.Repeat {
						u.toggleMainMenu()
					}
				case sdl.ScancodeTab, sdl.ScancodeF1:
					if !event.Key().Repeat {
						r.SetDebugAreas(!r.DebugAreas())
					}
				case sdl.ScancodeI:
					if !event.Key().Repeat {
						u.showInventory = !u.showInventory
						u.hoverSlot = -1
					}
				case sdl.Scancode0:
					if !event.Key().Repeat {
						u.screenshotPending = true
					}
				case sdl.Scancode1:
					if !event.Key().Repeat {
						if err := u.session.SaveGame(); err != nil {
							log.Printf("savegame: %v", err)
						}
					}
				}

			case sdl.EventKeyUp:
				key := event.Key()
				log.Printf("keyboard keyup: scancode=%d scancode_name=%q keycode=%d mod=0x%X repeat=%v resolved_keycode=%d menu_open=%v menu_editing_name=%v", int32(key.Scancode), sdl.GetScancodeName(key.Scancode), int32(key.Key), uint32(key.Mod), key.Repeat, int32(sdl.GetKeyFromScancode(key.Scancode, key.Mod, true)), u.menuOpen, u.menuEditingName)
				if u.menuOpen && u.menuEditingName {
					if int32(key.Scancode) == 40 || int32(key.Scancode) == 88 || int32(key.Key) == 13 {
						log.Printf("savegame: Return released while editing slot %d", u.menuSlot)
						u.confirmMenuSave()
						continue
					}
					if menuConfirmEvent(key) {
						u.confirmMenuSave()
						continue
					}
				}
				switch key.Scancode {
				case sdl.Scancode8:
					if !key.Repeat {
						u.toggleRecording()
					}
				}

			case sdl.EventMouseButtonDown:
				btn := event.Button()
				if btn.Down && btn.Button == uint8(sdl.ButtonLeft) {
					lx, ly := r.WindowToLogical(btn.X, btn.Y)
					u.handleClick(lx, ly)
				}

			case sdl.EventMouseButtonUp:
				btn := event.Button()
				if btn.Button == uint8(sdl.ButtonLeft) {
					u.handleMenuRelease()
				}

			case sdl.EventMouseMotion:
				m := event.Motion()
				lx, ly := r.WindowToLogical(m.X, m.Y)
				u.handleMouseMove(lx, ly)
			}
		}

		confirmDown := menuConfirmKeyboardState()
		if u.menuOpen && u.menuEditingName && confirmDown && !u.menuConfirmDown {
			u.confirmMenuSave()
		}
		u.menuConfirmDown = confirmDown

		if u.menuExit {
			running = false
			quit = true
		}
		if u.menuRestart {
			if screenRecording.recorder != nil {
				u.toggleRecording()
			}
			return false, nil
		}

		now := sdl.GetTicksNS()
		frameTime := float64(now-lastTicks) / 1e9
		lastTicks = now
		accumulator += min(frameTime, maxFrameTime)

		for accumulator >= fixedTimestep {
			u.update(fixedTimestep)
			accumulator -= fixedTimestep
			if u.session.Done() {
				running = false
			}
		}

		if err := u.draw(r); err != nil {
			return quit, fmt.Errorf("draw scene: %w", err)
		}

		u.captureScreenshotIfRequested(r)
		u.captureRecordingFrame(r, frameTime)

		if u.screenshotFlash > 0 {
			r.DrawScreenshotIndicator()
			u.screenshotFlash -= frameTime
		}

		if u.session.SavedVisible() {
			r.DrawSavedIndicator()
		}

		r.Present()
	}

	if !quit && !u.menuRestart && u.session.Done() {
		if err := fadeSceneToBlack(r, u.session.Scene(), u.fadeOutSeconds); err != nil {
			return quit, err
		}
	}
	return quit, nil
}

// runHeadless runs the simulation in real time (audio playback and thus
// speech-driven tasks cannot be fast-forwarded) until the session is idle,
// or -- if captureAfterSeconds > 0 -- for exactly that long regardless of
// lock state, then saves one screenshot and exits. The fixed-duration mode
// is for catching a mid-action frame (e.g. a playing cutscene) that would
// otherwise be gone by the time the action completes. Used for automated
// verification without a human clicking.
func (u *uiState) runHeadless(r *render.Renderer, screenshotPath string, captureAfterSeconds float64) error {
	const maxSteps = 60 * 60 // 60 seconds of real time, safety cap

	step := fixedTimestep // copy into a variable to force a runtime (not constant) duration conversion below
	sleepDuration := time.Duration(step * float64(time.Second))

	steps := maxSteps
	if captureAfterSeconds > 0 {
		steps = int(captureAfterSeconds / fixedTimestep)
	}

	for i := 0; i < steps; i++ {
		if captureAfterSeconds <= 0 && !u.session.Locked() {
			break
		}
		u.update(fixedTimestep)
		time.Sleep(sleepDuration)
	}

	if err := u.draw(r); err != nil {
		return fmt.Errorf("draw scene: %w", err)
	}

	if err := r.SavePNG(screenshotPath); err != nil {
		return fmt.Errorf("save screenshot: %w", err)
	}

	return nil
}
