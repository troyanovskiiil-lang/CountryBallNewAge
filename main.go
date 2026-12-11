package main

import (
	"fmt"
	"image"
	"image/color"
	_ "image/png"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

const (
	genWidth        = 6144
	maxScale        = 64.0
	minIslandPixels = 3
	minLakePixels   = 12
	mapFile         = "world.png"
)

const (
	terrainWater uint8 = 0
	terrainLand  uint8 = 1
)

const (
	flagFrontier uint8 = 1 << 0
	flagWarFront uint8 = 1 << 1
)

const (
	viewCountries = iota
	viewRegions
)

const (
	stateMenu = iota
	stateSelectCountry
	statePlaying
)

const (
	brushClaim = iota
	brushCede
	brushPan
)

var (
	waterColor = color.RGBA{36, 74, 128, 255}
	landColor  = color.RGBA{98, 152, 78, 255}
	coastColor = color.RGBA{196, 184, 128, 255}
	bgColor    = color.RGBA{12, 18, 30, 255}
)

type Region struct {
	ID               int32
	Terrain          uint8
	Pixels           int
	MinX, MinY       int
	MaxX, MaxY       int
	CenterX, CenterY float64
}

type World struct {
	Width, Height int
	Terrain       []uint8
	RegionOf      []int32
	Regions       []Region
}

func newWorld(w, h int, terrain []uint8) *World {
	world := &World{Width: w, Height: h, Terrain: terrain}
	world.buildRegions()
	world.cleanup()
	world.buildRegions()
	return world
}

func (w *World) buildRegions() {
	n := w.Width * w.Height
	w.RegionOf = make([]int32, n)
	for i := range w.RegionOf {
		w.RegionOf[i] = -1
	}
	w.Regions = w.Regions[:0]
	stack := make([]int32, 0, 4096)
	for start := 0; start < n; start++ {
		if w.RegionOf[start] != -1 {
			continue
		}
		id := int32(len(w.Regions))
		t := w.Terrain[start]
		r := Region{ID: id, Terrain: t, MinX: w.Width, MinY: w.Height, MaxX: -1, MaxY: -1}
		var sumX, sumY int64
		visit := func(nb int) {
			if w.RegionOf[nb] == -1 && w.Terrain[nb] == t {
				w.RegionOf[nb] = id
				stack = append(stack, int32(nb))
			}
		}
		w.RegionOf[start] = id
		stack = append(stack, int32(start))
		for len(stack) > 0 {
			cur := int(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
			x, y := cur%w.Width, cur/w.Width
			r.Pixels++
			sumX += int64(x)
			sumY += int64(y)
			r.MinX, r.MaxX = min(r.MinX, x), max(r.MaxX, x)
			r.MinY, r.MaxY = min(r.MinY, y), max(r.MaxY, y)
			if x > 0 {
				visit(cur - 1)
			}
			if x < w.Width-1 {
				visit(cur + 1)
			}
			if y > 0 {
				visit(cur - w.Width)
			}
			if y < w.Height-1 {
				visit(cur + w.Width)
			}
		}
		r.CenterX = float64(sumX)/float64(r.Pixels) + 0.5
		r.CenterY = float64(sumY)/float64(r.Pixels) + 0.5
		w.Regions = append(w.Regions, r)
	}
}

func (w *World) cleanup() {
	for i := range w.Terrain {
		r := w.Regions[w.RegionOf[i]]
		if r.Terrain == terrainLand && r.Pixels < minIslandPixels {
			w.Terrain[i] = terrainWater
		} else if r.Terrain == terrainWater && r.Pixels < minLakePixels {
			w.Terrain[i] = terrainLand
		}
	}
}

func loadTerrainFromImage(path string) (int, int, []uint8, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return 0, 0, nil, err
	}
	b := img.Bounds()
	w, h := b.Dx()-b.Dx()%4, b.Dy()-b.Dy()%4
	if w <= 0 || h <= 0 {
		return 0, 0, nil, fmt.Errorf("image too small")
	}
	terrain := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if !(c.A < 20 || c.B == 106 || (c.R < 30 && c.G < 30 && c.B < 30)) {
				terrain[y*w+x] = terrainLand
			}
		}
	}
	return w, h, terrain, nil
}

func loadWorld() *World {
	w, h, terrain, err := loadTerrainFromImage(mapFile)
	if err == nil {
		log.Printf("loaded %s (%dx%d)", mapFile, w, h)
		return newWorld(w, h, terrain)
	}
	if !os.IsNotExist(err) {
		log.Printf("cannot load %s: %v", mapFile, err)
	}
	h = mapHeight(genWidth)
	terrain, err = detailedTerrain(genWidth, h)
	if err != nil {
		log.Printf("missing detailed map data (%v) - using fallback rough map", err)
		terrain = roughTerrain(genWidth, h)
	}
	return newWorld(genWidth, h, terrain)
}

type uiRect struct{ x, y, w, h int }

func (r uiRect) contains(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

type Alliance struct {
	id      int
	name    string
	members []uint16
}

type cellSlot struct {
	owner uint16
	power float32
}

type Province struct {
	id         uint16
	name, kind string
	pixels     int
	minX, minY int
	maxX, maxY int
	sumX, sumY int64
	labelX     float64
	labelY     float64
}

type Country struct {
	name                   string
	color                  color.RGBA
	frontier, warFront     []int
	tex                    *ebiten.Image
	homeX, homeY           float64
	labelX, labelY         float64
	sumX, sumY             int64
	pixels                 int
	baseStrength           int
	baseDefense            int
	peoples, startPeoples  int64
	stamina                float64
	momentum, targetMom    float64
	waveTimer              int
	recentCap, recentLost  int
	westBalls, eastBalls   int
	northBalls, southBalls int
}

type touchPoint struct {
	currX, currY int
	prevX, prevY int
	movedDist    float64
	startedOnUI  bool
}

func (c *Country) popRatio() float64 {
	if c.startPeoples <= 0 {
		return 1.0
	}
	return math.Max(0, math.Min(1, float64(c.peoples)/float64(c.startPeoples)))
}

func (c *Country) effectiveStrength() int {
	stamFactor := 0.50 + 0.50*(c.stamina/100.0)
	popFactor := 0.25 + 0.75*c.popRatio()
	return max(1, int(math.Round(float64(c.baseStrength)*stamFactor*popFactor*(1.0+c.momentum))))
}

func (c *Country) effectiveDefense() int {
	stamFactor := 0.60 + 0.40*(c.stamina/100.0)
	popFactor := 0.25 + 0.75*c.popRatio()
	return max(1, int(math.Round(float64(c.baseDefense)*stamFactor*popFactor*(1.0+0.30*c.momentum))))
}

func (c *Country) maxBalls() int {
	if c.pixels == 0 || c.peoples <= 0 {
		return 0
	}
	baseCap := min(8+c.pixels/1800, 120)
	return max(1, int(math.Round(float64(baseCap)*(0.15+0.85*c.popRatio()))))
}

func (c *Country) combatTag() string {
	if c.stamina < 40 {
		return "Exhausted"
	}
	if c.momentum > 0.12 {
		return "Surge!"
	}
	if c.momentum < -0.12 {
		return "Setback"
	}
	return "Steady"
}

func formatPeoples(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.0fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

type Game struct {
	state              int
	viewMode           int
	isMobile           bool
	tick               int
	balls              []*Ball
	ballCounts         []int
	deathPops          []DeathPop
	gcols, grows       int
	cellEntries        [][]cellSlot
	dirtyCells         []int
	world              *World
	renderer           *MapRenderer
	owner, provinceOf  []uint16
	provinces          []*Province
	provByKey          map[string]uint16
	provCount          map[[2]uint16]int
	frontFlags         []uint8
	countries          []*Country
	alliances          []*Alliance
	nextAllianceID     int
	relations          map[[2]uint16]int
	improveCooldown    map[uint16]int
	warStartPix        map[[2]uint16]int
	playerID           uint16
	selectedID         uint16
	selectedProvID     uint16
	targetProvID       uint16
	wars               map[[2]uint16]bool
	peaceMode          bool
	peaceTargetID      uint16
	peaceClaim         []uint16
	peaceBrush         int
	peaceBrushRadius   int
	peaceDemanded      int
	peaceOffered       int
	peacePainting      bool
	lastPaintX         int
	lastPaintY         int
	winTitle           string
	winSub             string
	winTimer           int
	totalVictory       bool
	statusMsg          string
	statusTimer        int
	landRegions        int
	waterRegion        int
	scale, offX, offY  float64
	screenW, screenH   int
	fitted, dragging   bool
	ignoreReleaseClick bool
	movedDist          float64
	lastX, lastY       int
	touches            map[ebiten.TouchID]*touchPoint
	touchBuf           []ebiten.TouchID
	touchPainting      bool
	pinchActive        bool
	pinchPrevDist      float64
	pinchPrevMidX      float64
	pinchPrevMidY      float64
}

func newGame() *Game {
	world := loadWorld()
	gcols, grows := (world.Width+guardCell-1)/guardCell, (world.Height+guardCell-1)/guardCell
	isMob := runtime.GOOS == "android" || runtime.GOOS == "ios"
	g := &Game{
		isMobile:         isMob,
		world:            world,
		renderer:         newMapRenderer(world.Width, world.Height),
		owner:            make([]uint16, world.Width*world.Height),
		provinceOf:       make([]uint16, world.Width*world.Height),
		provByKey:        make(map[string]uint16),
		provCount:        make(map[[2]uint16]int),
		frontFlags:       make([]uint8, world.Width*world.Height),
		gcols:            gcols,
		grows:            grows,
		cellEntries:      make([][]cellSlot, gcols*grows),
		wars:             make(map[[2]uint16]bool),
		relations:        make(map[[2]uint16]int),
		improveCooldown:  make(map[uint16]int),
		warStartPix:      make(map[[2]uint16]int),
		touches:          make(map[ebiten.TouchID]*touchPoint),
		peaceBrushRadius: 8,
	}
	g.initTerrainColors()
	for _, r := range world.Regions {
		if r.Terrain == terrainLand {
			g.landRegions++
		} else {
			g.waterRegion++
		}
	}
	return g
}

func clampByte(v int) uint8 { return uint8(max(0, min(255, v))) }

func regionTint(base color.RGBA, provID uint16) color.RGBA {
	if provID == 0 {
		return base
	}
	h := uint32(provID) * 2654435761
	return color.RGBA{
		R: clampByte(int(base.R) + int((h>>0)&0x3F) - 32),
		G: clampByte(int(base.G) + int((h>>6)&0x3F) - 32),
		B: clampByte(int(base.B) + int((h>>12)&0x3F) - 32),
		A: 255,
	}
}

func (g *Game) terrainBaseColor(x, y, i int) color.RGBA {
	if g.world.Terrain[i] == terrainWater {
		return waterColor
	}
	w, h := g.world.Width, g.world.Height
	if (x > 0 && g.world.Terrain[i-1] == terrainWater) || (x < w-1 && g.world.Terrain[i+1] == terrainWater) ||
		(y > 0 && g.world.Terrain[i-w] == terrainWater) || (y < h-1 && g.world.Terrain[i+w] == terrainWater) {
		return coastColor
	}
	return landColor
}

func (g *Game) updatePixelColor(x, y, i int) {
	o := g.owner[i]
	if o == 0 {
		g.renderer.Set(x, y, g.terrainBaseColor(x, y, i))
		return
	}
	if g.peaceMode && len(g.peaceClaim) > i {
		if o != g.playerID && o != g.peaceTargetID {
			c := g.countries[o-1].color
			g.renderer.Set(x, y, color.RGBA{c.R / 2, c.G / 2, c.B / 2, 255})
			return
		}
		claim := g.peaceClaim[i]
		c := g.countries[claim-1].color
		if claim != o {
			if claim == g.playerID {
				c = color.RGBA{clampByte(int(c.R)/2 + 35), clampByte(int(c.G)/2 + 125), clampByte(int(c.B)/2 + 55), 255}
			} else {
				c = color.RGBA{clampByte(int(c.R)/2 + 130), clampByte(int(c.G)/2 + 110), clampByte(int(c.B)/2 + 20), 255}
			}
		}
		w := g.world.Width
		if (x > 0 && len(g.peaceClaim) > i-1 && g.peaceClaim[i-1] != claim) ||
			(y > 0 && len(g.peaceClaim) > i-w && g.peaceClaim[i-w] != claim) {
			c = color.RGBA{255, 255, 255, 255}
		}
		g.renderer.Set(x, y, c)
		return
	}

	c := g.countries[o-1].color
	if g.viewMode == viewCountries {
		g.renderer.Set(x, y, c)
		return
	}
	if p := g.provinceOf[i]; p != 0 {
		c = regionTint(c, p)
		if p == g.selectedProvID {
			c = color.RGBA{clampByte(int(c.R) + 38), clampByte(int(c.G) + 38), clampByte(int(c.B) + 38), 255}
		}
		if p == g.targetProvID {
			c = color.RGBA{clampByte(int(c.R)/2 + 125), clampByte(int(c.G)/2 + 35), clampByte(int(c.B)/2 + 15), 255}
		}
		w := g.world.Width
		if (x > 0 && g.world.Terrain[i-1] == terrainLand && g.provinceOf[i-1] != p) ||
			(y > 0 && g.world.Terrain[i-w] == terrainLand && g.provinceOf[i-w] != p) {
			c = color.RGBA{uint8(int(c.R) * 58 / 100), uint8(int(c.G) * 58 / 100), uint8(int(c.B) * 58 / 100), 255}
		}
	}
	g.renderer.Set(x, y, c)
}

func (g *Game) redrawMapColors() {
	w, h := g.world.Width, g.world.Height
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			g.updatePixelColor(x, y, row+x)
		}
	}
}

func (g *Game) redrawProvinceRect(provID uint16) {
	if provID == 0 || int(provID) > len(g.provinces) || g.viewMode != viewRegions {
		return
	}
	p := g.provinces[provID-1]
	if p.pixels == 0 {
		return
	}
	w := g.world.Width
	for y := p.minY; y <= p.maxY; y++ {
		row := y * w
		for x := p.minX; x <= p.maxX; x++ {
			if g.provinceOf[row+x] == provID {
				g.updatePixelColor(x, y, row+x)
			}
		}
	}
}

func (g *Game) setSelectedProvince(pid uint16) {
	if g.selectedProvID == pid {
		return
	}
	old := g.selectedProvID
	g.selectedProvID = pid
	g.redrawProvinceRect(old)
	g.redrawProvinceRect(pid)
}

func (g *Game) setTargetProvince(pid uint16) {
	if g.targetProvID == pid {
		return
	}
	old := g.targetProvID
	g.targetProvID = pid
	g.redrawProvinceRect(old)
	g.redrawProvinceRect(pid)
}

func (g *Game) initTerrainColors() {
	w, h := g.world.Width, g.world.Height
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			g.renderer.Set(x, y, g.terrainBaseColor(x, y, row+x))
		}
	}
}

func (g *Game) resetToMenu() {
	clear(g.owner)
	clear(g.provinceOf)
	clear(g.frontFlags)
	for _, ci := range g.dirtyCells {
		g.cellEntries[ci] = g.cellEntries[ci][:0]
	}
	g.dirtyCells = g.dirtyCells[:0]
	clear(g.wars)
	clear(g.relations)
	clear(g.improveCooldown)
	clear(g.warStartPix)
	clear(g.provByKey)
	clear(g.provCount)
	clear(g.touches)
	g.countries, g.provinces, g.alliances, g.balls, g.deathPops, g.ballCounts = nil, nil, nil, nil, nil, nil
	g.nextAllianceID = 1
	g.playerID, g.selectedID, g.selectedProvID, g.targetProvID = 0, 0, 0, 0
	g.viewMode = viewCountries
	g.peaceMode, g.peaceTargetID, g.peaceClaim = false, 0, nil
	g.peaceDemanded, g.peaceOffered = 0, 0
	g.touchPainting, g.pinchActive = false, false
	g.winTitle, g.winSub, g.winTimer, g.totalVictory = "", "", 0, false
	g.statusMsg, g.statusTimer = "", 0
	g.initTerrainColors()
	g.state = stateMenu
}

func (g *Game) addCellForce(ci int, owner uint16, amt float32) {
	entries := g.cellEntries[ci]
	if len(entries) == 0 {
		g.dirtyCells = append(g.dirtyCells, ci)
	}
	for k := range entries {
		if entries[k].owner == owner {
			entries[k].power += amt
			return
		}
	}
	g.cellEntries[ci] = append(entries, cellSlot{owner: owner, power: amt})
}

func (g *Game) getLocalForce(owner uint16, px, py int) float64 {
	if owner == 0 || px < 0 || py < 0 || px >= g.world.Width || py >= g.world.Height {
		return 0
	}
	ci := (py/guardCell)*g.gcols + px/guardCell
	for _, e := range g.cellEntries[ci] {
		if e.owner == owner {
			return float64(e.power)
		}
	}
	return 0
}

func (g *Game) getEnemyForceAt(myID uint16, px, py int) float64 {
	if myID == 0 || px < 0 || py < 0 || px >= g.world.Width || py >= g.world.Height {
		return 0
	}
	ci := (py/guardCell)*g.gcols + px/guardCell
	var total float64
	for _, e := range g.cellEntries[ci] {
		if e.owner != myID && g.atWar(myID, e.owner) {
			total += float64(e.power)
		}
	}
	return total
}

func (g *Game) getHalfCoverage(id uint16, px, py int) float64 {
	if id == 0 || int(id) > len(g.countries) {
		return 0
	}
	c := g.countries[id-1]
	total := c.westBalls + c.eastBalls
	if total == 0 {
		return 0
	}
	weCount, nsCount := c.eastBalls, c.southBalls
	if float64(px)+0.5 < c.labelX {
		weCount = c.westBalls
	}
	if float64(py)+0.5 < c.labelY {
		nsCount = c.northBalls
	}
	need := math.Max(1.0, float64(total)*0.35)
	return math.Min(math.Min(1.0, float64(weCount)/need), math.Min(1.0, float64(nsCount)/need))
}

func (g *Game) updateBallForces() {
	for _, ci := range g.dirtyCells {
		g.cellEntries[ci] = g.cellEntries[ci][:0]
	}
	g.dirtyCells = g.dirtyCells[:0]
	for _, c := range g.countries {
		c.westBalls, c.eastBalls, c.northBalls, c.southBalls = 0, 0, 0, 0
	}
	addRadius := func(cx, cy int, owner uint16, centerAmt float32) {
		if cx < 0 || cy < 0 || cx >= g.gcols || cy >= g.grows {
			return
		}
		g.addCellForce(cy*g.gcols+cx, owner, centerAmt)
		sideAmt := centerAmt * 0.5
		if cx > 0 {
			g.addCellForce(cy*g.gcols+cx-1, owner, sideAmt)
		}
		if cx < g.gcols-1 {
			g.addCellForce(cy*g.gcols+cx+1, owner, sideAmt)
		}
		if cy > 0 {
			g.addCellForce((cy-1)*g.gcols+cx, owner, sideAmt)
		}
		if cy < g.grows-1 {
			g.addCellForce((cy+1)*g.gcols+cx, owner, sideAmt)
		}
	}
	for _, b := range g.balls {
		c := g.countries[b.owner-1]
		if c.pixels == 0 {
			continue
		}
		if b.x < c.labelX {
			c.westBalls++
		} else {
			c.eastBalls++
		}
		if b.y < c.labelY {
			c.northBalls++
		} else {
			c.southBalls++
		}
		cx, cy := int(b.x)/guardCell, int(b.y)/guardCell
		if b.arrived {
			addRadius(cx, cy, b.owner, 1.3)
		} else {
			addRadius(cx, cy, b.owner, 0.8)
			if b.hasTarget && math.Hypot(float64(b.tx)-b.x, float64(b.ty)-b.y) < 48 {
				addRadius(b.tx/guardCell, b.ty/guardCell, b.owner, 0.6)
			}
		}
	}
}

func warKey(a, b uint16) [2]uint16 {
	if a < b {
		return [2]uint16{a, b}
	}
	return [2]uint16{b, a}
}

func (g *Game) atWar(a, b uint16) bool {
	return a != 0 && b != 0 && a != b && g.wars[warKey(a, b)]
}

func (g *Game) hasWars(id uint16) bool {
	for k, active := range g.wars {
		if active && (k[0] == id || k[1] == id) {
			return true
		}
	}
	return false
}

func (g *Game) endAllWars(id uint16) {
	for k := range g.wars {
		if k[0] == id || k[1] == id {
			delete(g.wars, k)
			delete(g.warStartPix, [2]uint16{k[0], k[1]})
			delete(g.warStartPix, [2]uint16{k[1], k[0]})
		}
	}
}

func (g *Game) getRelation(a, b uint16) int {
	if a == 0 || b == 0 {
		return 0
	}
	if a == b {
		return 100
	}
	if g.atWar(a, b) {
		return -100
	}
	return g.relations[warKey(a, b)]
}

func (g *Game) setRelation(a, b uint16, val int) {
	if a != 0 && b != 0 && a != b {
		g.relations[warKey(a, b)] = max(-100, min(100, val))
	}
}

func (g *Game) changeRelation(a, b uint16, delta int) {
	g.setRelation(a, b, g.getRelation(a, b)+delta)
}

func (g *Game) badRelationsList(id uint16) []string {
	var list []string
	for idx, c := range g.countries {
		oid := uint16(idx + 1)
		if oid != id && c.pixels > 0 && (g.atWar(id, oid) || g.getRelation(id, oid) <= -25) {
			list = append(list, c.name)
		}
	}
	return list
}

func (g *Game) countryAlliance(id uint16) *Alliance {
	for _, al := range g.alliances {
		for _, m := range al.members {
			if m == id {
				return al
			}
		}
	}
	return nil
}

func (g *Game) areAllies(a, b uint16) bool {
	al := g.countryAlliance(a)
	return al != nil && al == g.countryAlliance(b)
}

func (g *Game) canJoinAlliance(applicant uint16, al *Alliance) (bool, string) {
	sum, count := 0, 0
	for _, m := range al.members {
		if m == applicant || g.countries[m-1].pixels == 0 {
			continue
		}
		if g.atWar(applicant, m) {
			return false, fmt.Sprintf("at war with %s", g.countries[m-1].name)
		}
		rel := g.getRelation(applicant, m)
		if rel <= -25 {
			return false, fmt.Sprintf("bad relations with %s (%d)", g.countries[m-1].name, rel)
		}
		sum += rel
		count++
	}
	if count > 0 && sum/count < 0 {
		return false, "insufficient trust among members"
	}
	return true, ""
}

func (g *Game) joinAlliance(id uint16, al *Alliance) {
	if old := g.countryAlliance(id); old != nil {
		if old == al {
			return
		}
		g.leaveAlliance(id)
	}
	for _, m := range al.members {
		if g.getRelation(id, m) < 40 {
			g.setRelation(id, m, max(g.getRelation(id, m)+20, 40))
		}
	}
	al.members = append(al.members, id)
}

func (g *Game) leaveAlliance(id uint16) {
	al := g.countryAlliance(id)
	if al == nil {
		return
	}
	next := al.members[:0]
	for _, m := range al.members {
		if m != id {
			g.changeRelation(id, m, -15)
			next = append(next, m)
		}
	}
	al.members = next
	if len(al.members) <= 1 {
		out := g.alliances[:0]
		for _, item := range g.alliances {
			if item != al {
				out = append(out, item)
			}
		}
		g.alliances = out
	}
}

func (g *Game) formAlliance(name string, members ...uint16) *Alliance {
	al := &Alliance{id: g.nextAllianceID, name: name}
	g.nextAllianceID++
	for _, m := range members {
		if m == 0 || g.countries[m-1].pixels == 0 {
			continue
		}
		if old := g.countryAlliance(m); old != nil {
			g.leaveAlliance(m)
		}
		al.members = append(al.members, m)
	}
	for i := 0; i < len(al.members); i++ {
		for j := i + 1; j < len(al.members); j++ {
			if g.getRelation(al.members[i], al.members[j]) < 50 {
				g.setRelation(al.members[i], al.members[j], 50)
			}
		}
	}
	if len(al.members) >= 2 {
		g.alliances = append(g.alliances, al)
		return al
	}
	return nil
}

func (g *Game) setStatus(msg string) { g.statusMsg, g.statusTimer = msg, 260 }

func (g *Game) triggerWinBanner(annexedName string) {
	aliveOthers := 0
	for idx, c := range g.countries {
		if uint16(idx+1) != g.playerID && c.pixels > 0 {
			aliveOthers++
		}
	}
	if aliveOthers == 0 {
		g.totalVictory = true
		g.winTitle = "YOU WIN! - TOTAL VICTORY!"
		g.winSub = fmt.Sprintf("You annexed %s and unified the entire map!", annexedName)
		g.winTimer = 600
	} else {
		g.winTitle = "YOU WIN!"
		g.winSub = fmt.Sprintf("%s surrendered and was annexed by you!", annexedName)
		g.winTimer = 360
	}
}

func (g *Game) addFrontier(c *Country, i int) {
	if g.frontFlags[i]&flagFrontier == 0 {
		g.frontFlags[i] |= flagFrontier
		c.frontier = append(c.frontier, i)
	}
}

func (g *Game) addWarFront(c *Country, i int) {
	if g.frontFlags[i]&flagWarFront == 0 {
		g.frontFlags[i] |= flagWarFront
		c.warFront = append(c.warFront, i)
	}
}

func (g *Game) bordersEnemy(i int, id, enemy uint16) bool {
	w, h := g.world.Width, g.world.Height
	x, y := i%w, i/w
	check := func(nb int) bool { return g.world.Terrain[nb] == terrainLand && g.owner[nb] == enemy }
	return (x > 0 && check(i-1)) || (x < w-1 && check(i+1)) || (y > 0 && check(i-w)) || (y < h-1 && check(i+w))
}

func (g *Game) playerAtWarInProvince(pid uint16) bool {
	if pid == 0 || g.playerID == 0 {
		return false
	}
	for idx, c := range g.countries {
		oid := uint16(idx + 1)
		if c.pixels > 0 && g.atWar(g.playerID, oid) && g.provCount[[2]uint16{pid, oid}] > 0 {
			return true
		}
	}
	return false
}

func (g *Game) setWar(a, b uint16, active bool) {
	if a == 0 || b == 0 || a == b {
		return
	}
	k := warKey(a, b)
	if active {
		if !g.wars[k] {
			g.warStartPix[[2]uint16{a, b}] = g.countries[a-1].pixels
			g.warStartPix[[2]uint16{b, a}] = g.countries[b-1].pixels
		}
		g.wars[k] = true
		g.setRelation(a, b, -100)
		ca, cb := g.countries[a-1], g.countries[b-1]
		for _, i := range ca.frontier {
			if g.owner[i] == a && g.bordersEnemy(i, a, b) {
				g.addWarFront(ca, i)
			}
		}
		for _, i := range cb.frontier {
			if g.owner[i] == b && g.bordersEnemy(i, b, a) {
				g.addWarFront(cb, i)
			}
		}
		if ca.waveTimer <= 0 {
			ca.targetMom, ca.waveTimer = 0.15+rand.Float64()*0.15, 180+rand.IntN(180)
		}
		if cb.waveTimer <= 0 {
			cb.targetMom, cb.waveTimer = -0.05+rand.Float64()*0.20, 180+rand.IntN(180)
		}
	} else {
		delete(g.wars, k)
		delete(g.warStartPix, [2]uint16{a, b})
		delete(g.warStartPix, [2]uint16{b, a})
		if g.relations[k] < -35 {
			g.relations[k] = -35
		}
		if g.targetProvID != 0 && !g.playerAtWarInProvince(g.targetProvID) {
			g.setTargetProvince(0)
		}
	}
}

func (g *Game) declareWarWithAllies(attacker, defender uint16) {
	if attacker == 0 || defender == 0 || attacker == defender || g.areAllies(attacker, defender) {
		return
	}
	g.setWar(attacker, defender, true)
	atkName, defName := g.countries[attacker-1].name, g.countries[defender-1].name
	var joinedDef []string
	if defAl := g.countryAlliance(defender); defAl != nil {
		for _, ally := range defAl.members {
			if ally != defender && ally != attacker && g.countries[ally-1].pixels > 0 && !g.areAllies(attacker, ally) && !g.atWar(attacker, ally) {
				g.setWar(attacker, ally, true)
				joinedDef = append(joinedDef, g.countries[ally-1].name)
			}
		}
	}
	if atkAl := g.countryAlliance(attacker); atkAl != nil {
		for _, ally := range atkAl.members {
			if ally != attacker && ally != defender && g.countries[ally-1].pixels > 0 && !g.areAllies(defender, ally) && !g.atWar(ally, defender) && g.getRelation(ally, defender) < 20 {
				g.setWar(ally, defender, true)
			}
		}
	}
	if len(joinedDef) > 0 {
		g.setStatus(fmt.Sprintf("%s declared war on %s! Allies joined: %s", atkName, defName, strings.Join(joinedDef, ", ")))
	} else {
		g.setStatus(fmt.Sprintf("%s declared war on %s!", atkName, defName))
	}
}

func (g *Game) shouldAutoAnnex(winnerID, loserID uint16) bool {
	if loserID == 0 || loserID == g.playerID || !g.atWar(winnerID, loserID) {
		return false
	}
	lo := g.countries[loserID-1]
	if lo.pixels <= 0 {
		return false
	}
	startPix := max(1, g.warStartPix[[2]uint16{loserID, winnerID}])
	terrFrac := float64(lo.pixels) / float64(startPix)

	smallTerr := lo.pixels <= 180 || (terrFrac <= 0.22 && lo.pixels <= 1500)
	if startPix <= 200 {
		smallTerr = terrFrac <= 0.70 || lo.pixels <= 55
	}
	fewPeople := lo.popRatio() <= 0.45 || lo.peoples <= 180_000
	weakDef := lo.effectiveDefense() <= 24 || lo.stamina <= 30
	fewArmy := len(lo.warFront) == 0 || (int(loserID) < len(g.ballCounts) && g.ballCounts[loserID] <= 2)

	return smallTerr && fewPeople && weakDef && fewArmy
}

func (g *Game) annexCountry(winnerID, loserID uint16) {
	if winnerID == 0 || loserID == 0 || winnerID == loserID {
		return
	}
	winC := g.countries[winnerID-1]
	loseC := g.countries[loserID-1]
	if loseC.pixels == 0 {
		return
	}

	w, h := g.world.Width, g.world.Height
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			i := row + x
			if g.owner[i] == loserID {
				loseC.pixels--
				loseC.sumX -= int64(x)
				loseC.sumY -= int64(y)
				if pid := g.provinceOf[i]; pid != 0 {
					g.provCount[[2]uint16{pid, loserID}]--
				}
				g.addPixelToCountry(winC, winnerID, i)
			}
		}
	}

	loseC.pixels, loseC.sumX, loseC.sumY, loseC.peoples = 0, 0, 0, 0
	loseC.frontier, loseC.warFront = nil, nil
	g.endAllWars(loserID)
	g.leaveAlliance(loserID)

	if g.peaceMode && g.peaceTargetID == loserID {
		g.closePeaceMode()
	}
	if g.targetProvID != 0 && !g.playerAtWarInProvince(g.targetProvID) {
		g.setTargetProvince(0)
	}
	g.rebuildAllFrontiers()
	g.refreshCountryAnchors()

	if winnerID == g.playerID {
		g.triggerWinBanner(loseC.name)
		g.setStatus(fmt.Sprintf("YOU WIN! %s collapsed and was annexed!", loseC.name))
	} else {
		g.setStatus(fmt.Sprintf("%s collapsed and was annexed by %s!", loseC.name, winC.name))
	}
}

func (g *Game) checkWarCollapses() {
	if g.tick%20 != 0 {
		return
	}
	type pair struct{ w, l uint16 }
	var toAnnex []pair
	for k, active := range g.wars {
		if !active {
			continue
		}
		a, b := k[0], k[1]
		if g.countries[a-1].pixels == 0 || g.countries[b-1].pixels == 0 {
			continue
		}
		if g.shouldAutoAnnex(a, b) {
			toAnnex = append(toAnnex, pair{a, b})
		} else if g.shouldAutoAnnex(b, a) {
			toAnnex = append(toAnnex, pair{b, a})
		}
	}
	for _, p := range toAnnex {
		if g.countries[p.l-1].pixels > 0 && g.countries[p.w-1].pixels > 0 {
			g.annexCountry(p.w, p.l)
		}
	}
}

func (g *Game) openPeaceMode(enemyID uint16) {
	if enemyID == 0 || !g.atWar(g.playerID, enemyID) {
		return
	}
	n := g.world.Width * g.world.Height
	g.peaceClaim = make([]uint16, n)
	for i := 0; i < n; i++ {
		if o := g.owner[i]; o == g.playerID || o == enemyID {
			g.peaceClaim[i] = o
		}
	}
	g.peaceMode = true
	g.peaceTargetID = enemyID
	g.peaceBrush = brushClaim
	g.peaceDemanded, g.peaceOffered = 0, 0
	g.peacePainting, g.touchPainting = false, false
	g.redrawMapColors()
	g.setStatus(fmt.Sprintf("Draw the peace borders with %s! Paint which pixels you want to keep/take.", g.countries[enemyID-1].name))
}

func (g *Game) closePeaceMode() {
	g.peaceMode = false
	g.peaceTargetID = 0
	g.peaceClaim = nil
	g.peacePainting, g.touchPainting = false, false
	g.peaceDemanded, g.peaceOffered = 0, 0
	g.redrawMapColors()
}

func (g *Game) paintPeacePixel(px, py int, claimID uint16) {
	w, h := g.world.Width, g.world.Height
	r := g.peaceBrushRadius
	r2 := r * r
	y0, y1 := max(0, py-r), min(h-1, py+r)
	x0, x1 := max(0, px-r), min(w-1, px+r)
	for y := y0; y <= y1; y++ {
		dy := y - py
		row := y * w
		for x := x0; x <= x1; x++ {
			dx := x - px
			if dx*dx+dy*dy > r2 {
				continue
			}
			i := row + x
			orig := g.owner[i]
			if orig != g.playerID && orig != g.peaceTargetID {
				continue
			}
			old := g.peaceClaim[i]
			if old == claimID {
				continue
			}
			if old != orig {
				if old == g.playerID {
					g.peaceDemanded--
				} else {
					g.peaceOffered--
				}
			}
			g.peaceClaim[i] = claimID
			if claimID != orig {
				if claimID == g.playerID {
					g.peaceDemanded++
				} else {
					g.peaceOffered++
				}
			}
			g.updatePixelColor(x, y, i)
			if x+1 < w && g.owner[i+1] != 0 {
				g.updatePixelColor(x+1, y, i+1)
			}
			if y+1 < h && g.owner[i+w] != 0 {
				g.updatePixelColor(x, y+1, i+w)
			}
		}
	}
}

func (g *Game) paintPeaceStroke(x0, y0, x1, y1 int, claimID uint16) {
	dist := math.Hypot(float64(x1-x0), float64(y1-y0))
	step := math.Max(1.0, float64(g.peaceBrushRadius)*0.45)
	steps := max(1, int(math.Ceil(dist/step)))
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		px := int(math.Round(float64(x0) + float64(x1-x0)*t))
		py := int(math.Round(float64(y0) + float64(y1-y0)*t))
		g.paintPeacePixel(px, py, claimID)
	}
}

func (g *Game) evaluatePeaceOffer() (bool, string, int, float64) {
	me := g.countries[g.playerID-1]
	en := g.countries[g.peaceTargetID-1]

	startEn := max(1, g.warStartPix[[2]uint16{g.peaceTargetID, g.playerID}])
	startMe := max(1, g.warStartPix[[2]uint16{g.playerID, g.peaceTargetID}])
	enLossFrac := float64(startEn-en.pixels) / float64(startEn)
	meLossFrac := float64(startMe-me.pixels) / float64(startMe)

	enExhaust := math.Max(0, enLossFrac)*1.5 + (1.0-en.popRatio())*0.8 + (1.0-en.stamina/100.0)*0.4
	enPow := float64(en.effectiveStrength()+en.effectiveDefense()) * math.Sqrt(float64(max(1, en.pixels)))
	mePow := float64(me.effectiveStrength()+me.effectiveDefense()) * math.Sqrt(float64(max(1, me.pixels)))
	powerAdv := (mePow - enPow) / math.Max(1, mePow+enPow)

	willingness := enLossFrac*0.95 - math.Max(-0.35, meLossFrac)*0.40 + enExhaust*0.30 + powerAdv*0.45 - 0.12
	budget := int(math.Round(float64(en.pixels) * willingness))
	netDemand := g.peaceDemanded - g.peaceOffered

	if netDemand <= budget {
		return true, "", budget, enLossFrac
	}
	if enLossFrac < 0.08 && en.pixels > 500 && enPow >= mePow*0.85 {
		return false, fmt.Sprintf("%s rejected! Still strong (lost %.0f%%) and expects gains or more war.", en.name, math.Max(0, enLossFrac)*100), budget, enLossFrac
	}
	if budget < 0 {
		return false, fmt.Sprintf("%s rejected! Demands at least %d px from you for peace.", en.name, -budget+g.peaceDemanded), budget, enLossFrac
	}
	return false, fmt.Sprintf("%s rejected! Demanded %d px too much (max net: %+d px).", en.name, netDemand-budget, budget), budget, enLossFrac
}

func (g *Game) rebuildAllFrontiers() {
	w, h := g.world.Width, g.world.Height
	clear(g.frontFlags)
	for _, c := range g.countries {
		c.frontier = c.frontier[:0]
		c.warFront = c.warFront[:0]
	}
	for i, o := range g.owner {
		if o == 0 {
			continue
		}
		c := g.countries[o-1]
		x, y := i%w, i/w
		hasAny, hasWar := false, false
		check := func(nb int) {
			if g.world.Terrain[nb] != terrainLand {
				return
			}
			no := g.owner[nb]
			if no != o {
				hasAny = true
				if no != 0 && g.atWar(o, no) {
					hasWar = true
				}
			}
		}
		if x > 0 {
			check(i - 1)
		}
		if x < w-1 {
			check(i + 1)
		}
		if y > 0 {
			check(i - w)
		}
		if y < h-1 {
			check(i + w)
		}
		if hasAny {
			g.addFrontier(c, i)
		}
		if hasWar {
			g.addWarFront(c, i)
		}
	}
}

func (g *Game) applyPeaceTreaty() {
	w, h := g.world.Width, g.world.Height
	me := g.countries[g.playerID-1]
	en := g.countries[g.peaceTargetID-1]
	enID := g.peaceTargetID

	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			i := row + x
			orig := g.owner[i]
			if orig != g.playerID && orig != enID {
				continue
			}
			claim := g.peaceClaim[i]
			if claim == orig || (claim != g.playerID && claim != enID) {
				continue
			}
			oldC := g.countries[orig-1]
			newC := g.countries[claim-1]
			oldC.pixels--
			oldC.sumX -= int64(x)
			oldC.sumY -= int64(y)
			newC.pixels++
			newC.sumX += int64(x)
			newC.sumY += int64(y)
			g.owner[i] = claim
			if pid := g.provinceOf[i]; pid != 0 {
				g.provCount[[2]uint16{pid, orig}]--
				g.provCount[[2]uint16{pid, claim}]++
			}
		}
	}

	if en.pixels == 0 {
		g.endAllWars(enID)
		g.leaveAlliance(enID)
		en.peoples = 0
	}
	if me.pixels == 0 {
		g.endAllWars(g.playerID)
		g.leaveAlliance(g.playerID)
		me.peoples = 0
	}

	g.setWar(g.playerID, enID, false)
	g.rebuildAllFrontiers()
	g.refreshCountryAnchors()
	enName := en.name
	dem, off := g.peaceDemanded, g.peaceOffered
	g.closePeaceMode()
	if en.pixels == 0 {
		g.triggerWinBanner(enName)
		g.setStatus(fmt.Sprintf("YOU WIN! %s was annexed in the peace treaty!", enName))
	} else {
		g.setStatus(fmt.Sprintf("Peace signed with %s! (+%d px gained, -%d px ceded)", enName, dem, off))
	}
}

func (g *Game) addPixelToCountry(c *Country, id uint16, i int) {
	w := g.world.Width
	x, y := i%w, i/w
	g.owner[i] = id
	c.pixels++
	c.sumX += int64(x)
	c.sumY += int64(y)
	if pid := g.provinceOf[i]; pid != 0 {
		g.provCount[[2]uint16{pid, id}]++
	}
	g.updatePixelColor(x, y, i)
}

func (g *Game) claim(c *Country, id uint16, i int) {
	if g.world.Terrain[i] != terrainLand || g.owner[i] != 0 {
		return
	}
	g.addPixelToCountry(c, id, i)
	g.addFrontier(c, i)
}

func (g *Game) capture(c *Country, id uint16, i int, atk, def float64) {
	w, h := g.world.Width, g.world.Height
	x, y := i%w, i/w
	oldID := g.owner[i]
	old := g.countries[oldID-1]

	if old.pixels <= 1 {
		old.peoples = 0
	} else {
		terrLoss := int64(0.70 * float64(old.peoples) / float64(old.pixels))
		defCas := int64(float64(old.startPeoples) * 0.000014 * (atk / math.Max(def, 1)))
		old.peoples = max(0, old.peoples-terrLoss-defCas)
	}
	atkCas := int64(float64(c.startPeoples) * 0.000014 * (def / math.Max(atk, 1)))
	if c.peoples > 50 {
		atkCas = max(50, min(atkCas, c.peoples/100))
	}
	c.peoples = max(0, c.peoples-atkCas)

	old.pixels--
	old.sumX -= int64(x)
	old.sumY -= int64(y)
	old.recentLost++
	if pid := g.provinceOf[i]; pid != 0 {
		g.provCount[[2]uint16{pid, oldID}]--
	}

	g.addPixelToCountry(c, id, i)
	c.recentCap++
	drain := 0.48 / math.Sqrt(float64(max(c.pixels, 1200)))
	c.stamina = math.Max(15.0, c.stamina-drain)
	g.addFrontier(c, i)
	g.addWarFront(c, i)

	expose := func(nb int) {
		if g.world.Terrain[nb] != terrainLand {
			return
		}
		if o := g.owner[nb]; o == oldID {
			g.addFrontier(old, nb)
			g.addWarFront(old, nb)
		} else if o != 0 && o != id && g.atWar(id, o) {
			g.addWarFront(g.countries[o-1], nb)
		}
	}
	if x > 0 {
		expose(i - 1)
	}
	if x < w-1 {
		expose(i + 1)
	}
	if y > 0 {
		expose(i - w)
	}
	if y < h-1 {
		expose(i + w)
	}

	if pid := g.provinceOf[i]; pid != 0 && pid == g.targetProvID && id == g.playerID && !g.playerAtWarInProvince(pid) {
		name := g.provinces[pid-1].name
		g.setTargetProvince(0)
		g.setStatus(fmt.Sprintf("Captured %s!", name))
	}
	if old.pixels == 0 {
		g.endAllWars(oldID)
		g.leaveAlliance(oldID)
		old.frontier, old.warFront, old.peoples = nil, nil, 0
		if g.peaceMode && g.peaceTargetID == oldID {
			g.closePeaceMode()
		}
		if id == g.playerID {
			g.triggerWinBanner(old.name)
			g.setStatus(fmt.Sprintf("YOU WIN! %s has been annexed!", old.name))
		} else {
			g.setStatus(fmt.Sprintf("%s has been defeated!", old.name))
		}
	} else if g.shouldAutoAnnex(id, oldID) {
		g.annexCountry(id, oldID)
	}
}

func (g *Game) refreshCountryAnchors() {
	w, h := g.world.Width, g.world.Height
	for idx, c := range g.countries {
		if c.pixels == 0 {
			continue
		}
		id := uint16(idx + 1)
		cx, cy := float64(c.sumX)/float64(c.pixels)+0.5, float64(c.sumY)/float64(c.pixels)+0.5
		ix, iy := int(cx), int(cy)
		if ix >= 0 && iy >= 0 && ix < w && iy < h && g.owner[iy*w+ix] == id {
			c.labelX, c.labelY = cx, cy
		} else {
			bestIdx, bestDist := -1, math.MaxFloat64
			step := max(1, len(c.frontier)/64)
			for k := 0; k < len(c.frontier); k += step {
				fi := c.frontier[k]
				if g.owner[fi] != id {
					continue
				}
				fx, fy := float64(fi%w)+0.5, float64(fi/w)+0.5
				if d := (fx-cx)*(fx-cx) + (fy-cy)*(fy-cy); d < bestDist {
					bestDist, bestIdx = d, fi
				}
			}
			if bestIdx >= 0 {
				c.labelX, c.labelY = float64(bestIdx%w)+0.5, float64(bestIdx/w)+0.5
			}
		}
		hx, hy := int(c.homeX), int(c.homeY)
		if hx < 0 || hy < 0 || hx >= w || hy >= h || g.owner[hy*w+hx] != id {
			c.homeX, c.homeY = c.labelX, c.labelY
		}
	}
}

func randColor() color.RGBA {
	return color.RGBA{uint8(60 + rand.IntN(196)), uint8(60 + rand.IntN(196)), uint8(60 + rand.IntN(196)), 255}
}

func (g *Game) addCountry(n *Nation, homeX, homeY float64) (*Country, uint16) {
	c := &Country{
		homeX: homeX, homeY: homeY, labelX: homeX, labelY: homeY,
		color: randColor(), baseStrength: 25, baseDefense: 25,
		peoples: 500_000, startPeoples: 500_000, stamina: 100.0,
	}
	if n != nil {
		c.name, c.color = n.Name, n.Color
		c.baseStrength, c.baseDefense = n.Strength, n.Defense
		c.peoples, c.startPeoples = n.Peoples, n.Peoples
		c.tex = loadBallTexture(n.Texture, c.color)
	} else {
		c.name = fmt.Sprintf("State %d", len(g.countries)+1)
		c.tex = circleImage(c.color)
	}
	g.countries = append(g.countries, c)
	return c, uint16(len(g.countries))
}

func (g *Game) ensureProvince(countryKey, name, kind string) uint16 {
	key := countryKey + ":" + name
	if id, ok := g.provByKey[key]; ok {
		return id
	}
	p := &Province{
		id: uint16(len(g.provinces) + 1), name: name, kind: kind,
		minX: g.world.Width, minY: g.world.Height, maxX: -1, maxY: -1,
	}
	g.provinces = append(g.provinces, p)
	g.provByKey[key] = p.id
	return p.id
}

func (g *Game) snapUnassignedProvinces(countryID uint16) {
	w, h := g.world.Width, g.world.Height
	n := w * h
	queue := make([]int, 0, 4096)
	for i := 0; i < n; i++ {
		if g.owner[i] == countryID && g.provinceOf[i] != 0 {
			x, y := i%w, i/w
			if (x > 0 && g.owner[i-1] == countryID && g.provinceOf[i-1] == 0) ||
				(x < w-1 && g.owner[i+1] == countryID && g.provinceOf[i+1] == 0) ||
				(y > 0 && g.owner[i-w] == countryID && g.provinceOf[i-w] == 0) ||
				(y < h-1 && g.owner[i+w] == countryID && g.provinceOf[i+w] == 0) {
				queue = append(queue, i)
			}
		}
	}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		pid := g.provinceOf[cur]
		x, y := cur%w, cur/w
		push := func(nb int) {
			if g.owner[nb] == countryID && g.provinceOf[nb] == 0 {
				g.provinceOf[nb] = pid
				queue = append(queue, nb)
			}
		}
		if x > 0 {
			push(cur - 1)
		}
		if x < w-1 {
			push(cur + 1)
		}
		if y > 0 {
			push(cur - w)
		}
		if y < h-1 {
			push(cur + w)
		}
	}
}

func (g *Game) finalizeProvinces() {
	w, h := g.world.Width, g.world.Height
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			i := row + x
			pid := g.provinceOf[i]
			if pid == 0 {
				continue
			}
			p := g.provinces[pid-1]
			p.pixels++
			p.sumX += int64(x)
			p.sumY += int64(y)
			p.minX, p.maxX = min(p.minX, x), max(p.maxX, x)
			p.minY, p.maxY = min(p.minY, y), max(p.maxY, y)
			if o := g.owner[i]; o != 0 {
				g.provCount[[2]uint16{pid, o}]++
			}
		}
	}
	for _, p := range g.provinces {
		if p.pixels > 0 {
			p.labelX = float64(p.sumX)/float64(p.pixels) + 0.5
			p.labelY = float64(p.sumY)/float64(p.pixels) + 0.5
		}
	}
}

func mapGermanAdmin1(f Admin1Feature) (string, string) {
	switch f.Iso31662 {
	case "DE-BY":
		return "Bavaria", "Land"
	case "DE-BW":
		return "Baden-Württemberg", "Land"
	case "DE-HE":
		return "Hesse", "Land"
	case "DE-RP":
		return "Rhineland-Palatinate", "Land"
	case "DE-SL":
		return "Saarland", "Land"
	case "DE-NW":
		return "North Rhine-Westphalia", "Land"
	case "DE-NI", "DE-HB":
		return "Hanover & Lower Saxony", "Land"
	case "DE-SH", "DE-HH":
		return "Schleswig-Holstein", "Land"
	case "DE-MV":
		return "Mecklenburg", "Land"
	case "DE-BB", "DE-BE":
		return "Brandenburg", "Province"
	case "DE-ST":
		return "Saxony-Anhalt", "Province"
	case "DE-SN":
		return "Saxony", "Land"
	case "DE-TH":
		return "Thuringia", "Land"
	case "AT-1":
		return "Burgenland", "Reichsgau"
	case "AT-2":
		return "Carinthia", "Reichsgau"
	case "AT-3", "AT-9":
		return "Lower Austria", "Reichsgau"
	case "AT-4":
		return "Upper Austria", "Reichsgau"
	case "AT-5":
		return "Salzburg", "Reichsgau"
	case "AT-6":
		return "Styria", "Reichsgau"
	case "AT-7":
		return "Tyrol", "Reichsgau"
	case "AT-8":
		return "Vorarlberg", "Reichsgau"
	}
	return f.Name, "Land"
}

func featureCenterLonLat(polys [][][]lonLat) (float64, float64) {
	var sx, sy float64
	var cnt int
	for _, poly := range polys {
		for _, ring := range poly {
			for _, pt := range ring {
				sx += pt[0]
				sy += pt[1]
				cnt++
			}
		}
	}
	if cnt == 0 {
		return 0, 0
	}
	return sx / float64(cnt), sy / float64(cnt)
}

func mapCzechAdmin1(f Admin1Feature) (string, string) {
	ln := strings.ToLower(f.Name)
	if strings.Contains(ln, "morav") || strings.Contains(ln, "olomouc") || strings.Contains(ln, "zlín") || strings.Contains(ln, "zlin") || strings.Contains(ln, "brno") {
		return "Moravia-Silesia", "Land"
	}
	switch f.Iso31662 {
	case "CZ-64", "CZ-71", "CZ-72", "CZ-80", "CZ-JM", "CZ-OL", "CZ-ZL", "CZ-MO":
		return "Moravia-Silesia", "Land"
	}
	if lon, _ := featureCenterLonLat(f.Polys); lon > 15.65 {
		return "Moravia-Silesia", "Land"
	}
	return "Bohemia", "Land"
}

func mapEstoniaAdmin1(f Admin1Feature) (string, string) {
	ln := strings.ToLower(f.Name)
	switch {
	case strings.Contains(ln, "saare") || strings.Contains(ln, "hiiu") || strings.Contains(ln, "lääne") || strings.Contains(ln, "laane") || strings.Contains(ln, "pärnu") || strings.Contains(ln, "parnu"):
		return "West Estonia & Islands", "Region"
	case strings.Contains(ln, "harju") || strings.Contains(ln, "viru") || strings.Contains(ln, "rapla"):
		return "North Estonia", "Region"
	case strings.Contains(ln, "järva") || strings.Contains(ln, "jarva") || strings.Contains(ln, "viljandi") || strings.Contains(ln, "jõgeva") || strings.Contains(ln, "jogeva"):
		return "Central Estonia", "Region"
	}
	return "South Estonia & Petseri", "Region"
}

func mapLatviaAdmin1(f Admin1Feature) (string, string) {
	lon, lat := featureCenterLonLat(f.Polys)
	if lon < 23.15 && lat > 56.35 {
		return "Kurzeme", "Region"
	}
	if lon >= 25.90 && lat < 57.55 {
		return "Latgale & Abrene", "Region"
	}
	if lat < 56.82 {
		return "Zemgale", "Region"
	}
	return "Vidzeme", "Region"
}

func mapLithuaniaAdmin1(f Admin1Feature) (string, string) {
	ln := strings.ToLower(f.Name)
	switch {
	case strings.Contains(ln, "klaip"):
		return "Klaipėda (Memelland)", "Region"
	case strings.Contains(ln, "telš") || strings.Contains(ln, "tels") || strings.Contains(ln, "šiaul") || strings.Contains(ln, "siaul") || strings.Contains(ln, "taurag"):
		return "Samogitia", "Region"
	case strings.Contains(ln, "marijamp") || strings.Contains(ln, "alyt"):
		return "Suvalkija & Dzūkija", "Region"
	}
	return "Aukštaitija", "Region"
}

func mapUSSRAdmin1(f Admin1Feature) (string, string) {
	switch f.Adm0A3 {
	case "MDA":
		return "Moldavian ASSR", "ASSR"
	case "ARM":
		return "Armenian SSR", "Republic"
	case "GEO":
		return "Georgian SSR", "Republic"
	case "AZE":
		return "Azerbaijan SSR", "Republic"
	case "BLR":
		return f.Name + " (BSSR)", "Oblast"
	case "UKR":
		return f.Name + " (UkrSSR)", "Oblast"
	case "KAZ":
		return f.Name + " (KazSSR)", "Oblast"
	case "UZB", "TKM", "TJK", "KGZ":
		return f.Name + " SSR", "Region"
	}
	return f.Name, "Oblast"
}

func (g *Game) spawn(i int) {
	if g.world.Terrain[i] != terrainLand || g.owner[i] != 0 || len(g.countries) >= math.MaxUint16 {
		return
	}
	c, id := g.addCountry(nil, float64(i%g.world.Width)+0.5, float64(i/g.world.Width)+0.5)
	g.claim(c, id, i)
	for k := 0; k < 3; k++ {
		g.addBall(id)
	}
}

func (g *Game) startScenario(s Scenario) {
	g.resetToMenu()
	w, h := g.world.Width, g.world.Height
	mask := make([]uint8, w*h)

	geoPolys, err := loadBorders1938(s.Nations)
	if err != nil {
		log.Printf("cannot load world_1938.geojson (%v) - using fallback USSR Asia borders", err)
	}
	adm0Set := map[string]bool{
		"DEU": true, "AUT": true, "CZE": true, "SVK": true,
		"EST": true, "LVA": true, "LTU": true,
		"RUS": true, "UKR": true, "BLR": true, "GEO": true, "ARM": true,
		"AZE": true, "KAZ": true, "UZB": true, "TKM": true, "TJK": true, "KGZ": true, "MDA": true,
	}
	admin1, err := loadAdmin1(adm0Set)
	if err != nil {
		log.Printf("cannot load ne_10m_admin_1_states_provinces.geojson (%v) - using fallback regions", err)
	}
	byAdm0 := make(map[string][]Admin1Feature)
	for _, af := range admin1 {
		byAdm0[af.Adm0A3] = append(byAdm0[af.Adm0A3], af)
	}

	countryByName := make(map[string]uint16)
	for _, n := range s.Nations {
		hx, hy := project(lonLat{n.Lon, n.Lat}, w, h)
		_, id := g.addCountry(&n, hx, hy)
		countryByName[n.Name] = id
	}

	rasterizeToCountry := func(countryKey string, cid uint16, pName, pKind string, polys [][][]lonLat, onlyUnowned bool) {
		pid := g.ensureProvince(countryKey, pName, pKind)
		clear(mask)
		for _, poly := range polys {
			fillRings(mask, w, h, poly, 1)
		}
		c := g.countries[cid-1]
		for i, m := range mask {
			if m != 1 || g.world.Terrain[i] != terrainLand {
				continue
			}
			if onlyUnowned && g.owner[i] != 0 {
				continue
			}
			if !onlyUnowned && g.owner[i] != cid {
				continue
			}
			if g.owner[i] == 0 {
				g.addPixelToCountry(c, cid, i)
			}
			g.provinceOf[i] = pid
		}
	}

	// 1. GERMANY 1938
	gerID := countryByName["Germany"]
	gerC := g.countries[gerID-1]
	if len(byAdm0["DEU"]) > 0 && len(byAdm0["AUT"]) > 0 {
		for _, af := range byAdm0["DEU"] {
			pName, pKind := mapGermanAdmin1(af)
			rasterizeToCountry("Germany", gerID, pName, pKind, af.Polys, true)
		}
		for _, af := range byAdm0["AUT"] {
			pName, pKind := mapGermanAdmin1(af)
			rasterizeToCountry("Germany", gerID, pName, pKind, af.Polys, true)
		}
	} else {
		clear(mask)
		fillRings(mask, w, h, germany1938, 1)
		for i, m := range mask {
			if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
				g.addPixelToCountry(gerC, gerID, i)
			}
		}
		for _, rd := range germanyWestFallback1938 {
			rasterizeToCountry("Germany", gerID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	for _, rd := range germanyEast1938 {
		rasterizeToCountry("Germany", gerID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, true)
	}
	rasterizeToCountry("Germany", gerID, sudetenland1938.Name, sudetenland1938.Kind, [][][]lonLat{sudetenland1938.Rings}, true)
	g.snapUnassignedProvinces(gerID)

	// 2. POLAND 1938
	polID := countryByName["Poland"]
	polC := g.countries[polID-1]
	clear(mask)
	fillRings(mask, w, h, poland1938, 1)
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(polC, polID, i)
		}
	}
	for _, rd := range polandVoivodeships1938 {
		rasterizeToCountry("Poland", polID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
	}
	g.snapUnassignedProvinces(polID)

	// 3. CZECHOSLOVAKIA 1938
	czeID := countryByName["Czechoslovakia"]
	czeC := g.countries[czeID-1]
	if len(byAdm0["CZE"]) > 0 && len(byAdm0["SVK"]) > 0 {
		for _, af := range byAdm0["CZE"] {
			pName, pKind := mapCzechAdmin1(af)
			rasterizeToCountry("Czechoslovakia", czeID, pName, pKind, af.Polys, true)
		}
		for _, af := range byAdm0["SVK"] {
			rasterizeToCountry("Czechoslovakia", czeID, "Slovakia", "Land", af.Polys, true)
		}
		foundRuthenia := false
		for _, af := range byAdm0["UKR"] {
			ln := strings.ToLower(af.Name)
			if af.Iso31662 == "UA-21" || strings.Contains(ln, "transcarpath") || strings.Contains(ln, "zakarpatt") {
				rasterizeToCountry("Czechoslovakia", czeID, "Carpathian Ruthenia", "Land", af.Polys, true)
				foundRuthenia = true
			}
		}
		if !foundRuthenia {
			rd := czechoslovakiaLands1938[3]
			rasterizeToCountry("Czechoslovakia", czeID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, true)
		}
	} else {
		clear(mask)
		fillRings(mask, w, h, czechoslovakia1938, 1)
		for i, m := range mask {
			if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
				g.addPixelToCountry(czeC, czeID, i)
			}
		}
		for _, rd := range czechoslovakiaLands1938 {
			rasterizeToCountry("Czechoslovakia", czeID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	g.snapUnassignedProvinces(czeID)

	// 4. ESTONIA 1938
	estID := countryByName["Estonia"]
	estC := g.countries[estID-1]
	clear(mask)
	fillRings(mask, w, h, estonia1938, 1)
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(estC, estID, i)
		}
	}
	if len(byAdm0["EST"]) > 0 {
		for _, af := range byAdm0["EST"] {
			pName, pKind := mapEstoniaAdmin1(af)
			rasterizeToCountry("Estonia", estID, pName, pKind, af.Polys, false)
		}
	} else {
		for _, rd := range estoniaRegions1938 {
			rasterizeToCountry("Estonia", estID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	g.snapUnassignedProvinces(estID)

	// 5. LATVIA 1938
	latID := countryByName["Latvia"]
	latC := g.countries[latID-1]
	clear(mask)
	fillRings(mask, w, h, latvia1938, 1)
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(latC, latID, i)
		}
	}
	if len(byAdm0["LVA"]) > 0 {
		for _, af := range byAdm0["LVA"] {
			pName, pKind := mapLatviaAdmin1(af)
			rasterizeToCountry("Latvia", latID, pName, pKind, af.Polys, false)
		}
	} else {
		for _, rd := range latviaRegions1938 {
			rasterizeToCountry("Latvia", latID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	g.snapUnassignedProvinces(latID)

	// 6. LITHUANIA 1938
	litID := countryByName["Lithuania"]
	litC := g.countries[litID-1]
	clear(mask)
	fillRings(mask, w, h, lithuania1938, 1)
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(litC, litID, i)
		}
	}
	if len(byAdm0["LTU"]) > 0 {
		for _, af := range byAdm0["LTU"] {
			pName, pKind := mapLithuaniaAdmin1(af)
			rasterizeToCountry("Lithuania", litID, pName, pKind, af.Polys, false)
		}
	} else {
		for _, rd := range lithuaniaRegions1938 {
			rasterizeToCountry("Lithuania", litID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	g.snapUnassignedProvinces(litID)

	// 7. USSR 1938
	ussrID := countryByName["USSR"]
	ussrC := g.countries[ussrID-1]
	clear(mask)
	fillRings(mask, w, h, ussr1938, 1)
	if polys := geoPolys["USSR"]; len(polys) > 0 {
		cutX := int(math.Floor((41.5 + 180.0) / 360.0 * float64(w)))
		geoMask := make([]uint8, w*h)
		for _, poly := range polys {
			fillRings(geoMask, w, h, poly, 1)
		}
		for y := 0; y < h; y++ {
			row := y * w
			for x := cutX; x < w; x++ {
				if geoMask[row+x] == 1 {
					mask[row+x] = 1
				}
			}
		}
	}
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(ussrC, ussrID, i)
		}
	}
	ussrAdm0 := []string{"RUS", "UKR", "BLR", "GEO", "ARM", "AZE", "KAZ", "UZB", "TKM", "TJK", "KGZ", "MDA"}
	loadedUSSRAdmin1 := false
	for _, code := range ussrAdm0 {
		for _, af := range byAdm0[code] {
			ln := strings.ToLower(af.Name)
			if af.Iso31662 == "RU-KGD" || strings.Contains(ln, "kaliningrad") {
				continue
			}
			if af.Iso31662 == "UA-21" || strings.Contains(ln, "transcarpath") || strings.Contains(ln, "zakarpatt") {
				continue
			}
			pName, pKind := mapUSSRAdmin1(af)
			rasterizeToCountry("USSR", ussrID, pName, pKind, af.Polys, false)
			loadedUSSRAdmin1 = true
		}
	}
	if !loadedUSSRAdmin1 {
		for _, rd := range ussrFallbackRegions1938 {
			rasterizeToCountry("USSR", ussrID, rd.Name, rd.Kind, [][][]lonLat{rd.Rings}, false)
		}
	}
	g.snapUnassignedProvinces(ussrID)

	// 8. FREE CITY OF DANZIG 1938
	danID := countryByName["Free City of Danzig"]
	danC := g.countries[danID-1]
	clear(mask)
	fillRings(mask, w, h, danzig1938, 1)
	var danPixels []int
	for i, m := range mask {
		if m == 1 && g.world.Terrain[i] == terrainLand && g.owner[i] == 0 {
			g.addPixelToCountry(danC, danID, i)
			danPixels = append(danPixels, i)
		}
	}
	if len(danPixels) >= 50 {
		pid := g.ensureProvince("Free City of Danzig", "Free City of Danzig", "City-State")
		for _, i := range danPixels {
			g.provinceOf[i] = pid
		}
	}

	g.finalizeProvinces()

	g.setRelation(estID, latID, 70)
	g.setRelation(estID, litID, 60)
	g.setRelation(latID, litID, 65)
	g.formAlliance("Baltic Entente", estID, latID, litID)

	g.setRelation(polID, litID, -60)
	g.setRelation(gerID, litID, -55)
	g.setRelation(gerID, polID, -40)
	g.setRelation(gerID, ussrID, -80)
	g.setRelation(polID, ussrID, -65)
	g.setRelation(ussrID, estID, -35)
	g.setRelation(ussrID, latID, -35)
	g.setRelation(ussrID, litID, -30)
	g.setRelation(polID, estID, 15)
	g.setRelation(polID, latID, 20)
	g.setRelation(gerID, estID, -10)
	g.setRelation(gerID, latID, -15)
	g.setRelation(gerID, czeID, -85)
	g.setRelation(polID, czeID, -45)
	g.setRelation(ussrID, czeID, 35)
	g.setRelation(czeID, estID, 15)
	g.setRelation(czeID, latID, 15)
	g.setRelation(czeID, litID, 15)
	g.setRelation(gerID, danID, 85)
	g.setRelation(polID, danID, -35)
	g.setRelation(ussrID, danID, -30)
	g.setRelation(czeID, danID, -15)

	g.rebuildAllFrontiers()
	g.refreshCountryAnchors()
	for id, c := range g.countries {
		initBalls := min(8+c.pixels/4000, 36)
		for k := 0; k < initBalls; k++ {
			g.addBall(uint16(id + 1))
		}
	}
	if g.screenW > 0 && g.screenH > 0 {
		g.focusCapitals(s)
	}
	g.state = stateSelectCountry
}

func (g *Game) focusCapitals(s Scenario) {
	if len(s.Nations) == 0 {
		return
	}
	minLon, maxLon := s.Nations[0].Lon, s.Nations[0].Lon
	minLat, maxLat := s.Nations[0].Lat, s.Nations[0].Lat
	for _, n := range s.Nations[1:] {
		minLon, maxLon = min(minLon, n.Lon), max(maxLon, n.Lon)
		minLat, maxLat = min(minLat, n.Lat), max(maxLat, n.Lat)
	}
	x0, y0 := project(lonLat{minLon - 10, maxLat + 8}, g.world.Width, g.world.Height)
	x1, y1 := project(lonLat{maxLon + 10, minLat - 8}, g.world.Width, g.world.Height)
	bw, bh := math.Max(1, x1-x0), math.Max(1, y1-y0)
	g.scale = math.Min(maxScale, math.Max(g.minScale(), math.Min(float64(g.screenW)/bw, float64(g.screenH)/bh)))
	g.offX = float64(g.screenW)/2 - (x0+x1)/2*g.scale
	g.offY = float64(g.screenH)/2 - (y0+y1)/2*g.scale
	g.clamp()
}

func (g *Game) updateWarDynamics() {
	for n, c := range g.countries {
		if c.pixels == 0 {
			continue
		}
		id := uint16(n + 1)
		if !g.hasWars(id) {
			c.stamina = math.Min(100.0, c.stamina+0.16)
			c.targetMom = 0
			c.momentum += (0 - c.momentum) * 0.04
			c.recentCap, c.recentLost, c.waveTimer = 0, 0, 0
			if g.tick%30 == 0 && c.peoples < c.startPeoples {
				growth := max(1, int64(float64(c.startPeoples)*0.00015))
				c.peoples = min(c.startPeoples, c.peoples+growth)
			}
			continue
		}
		if len(c.warFront) > 0 {
			if g.tick%10 == 0 && c.peoples > 0 {
				frontScale := float64(min(len(c.warFront), 350)) / 350.0
				attrition := int64(float64(c.startPeoples) * 0.00030 * frontScale)
				c.peoples = max(0, c.peoples-attrition)
			}
			c.stamina = math.Min(100.0, c.stamina+0.02)
			if c.recentLost > c.recentCap+10 {
				c.stamina = math.Min(100.0, c.stamina+0.03)
			}
		}
		c.waveTimer--
		if c.waveTimer <= 0 {
			c.waveTimer = 180 + rand.IntN(240)
			wave := -0.20 + rand.Float64()*0.50
			if c.stamina < 40 {
				wave -= 0.15
			}
			if c.recentLost > c.recentCap+25 && c.stamina > 50 {
				wave += 0.18
			}
			c.targetMom = math.Max(-0.30, math.Min(0.35, wave))
			c.recentCap, c.recentLost = 0, 0
		}
		c.momentum += (c.targetMom - c.momentum) * 0.03
	}
}

func (g *Game) updateNPCDiplomacy() {
	if g.tick%180 != 0 || len(g.countries) < 2 {
		return
	}
	var aliveNPCs []uint16
	for idx, c := range g.countries {
		id := uint16(idx + 1)
		if c.pixels > 0 && id != g.playerID {
			aliveNPCs = append(aliveNPCs, id)
		}
	}
	if len(aliveNPCs) < 2 {
		return
	}
	npcID := aliveNPCs[rand.IntN(len(aliveNPCs))]
	npc := g.countries[npcID-1]
	if g.hasWars(npcID) {
		return
	}
	if g.countryAlliance(npcID) == nil && rand.IntN(3) == 0 {
		if len(g.alliances) > 0 && rand.IntN(2) == 0 {
			al := g.alliances[rand.IntN(len(g.alliances))]
			ok, reason := g.canJoinAlliance(npcID, al)
			if ok {
				g.joinAlliance(npcID, al)
				g.setStatus(fmt.Sprintf("%s joined %s!", npc.name, al.name))
				return
			}
			if rand.IntN(3) == 0 {
				g.setStatus(fmt.Sprintf("%s rejected by %s (%s)", npc.name, al.name, reason))
				return
			}
		}
		otherID := aliveNPCs[rand.IntN(len(aliveNPCs))]
		if otherID != npcID && g.countryAlliance(otherID) == nil && !g.atWar(npcID, otherID) && g.getRelation(npcID, otherID) >= 10 {
			pactName := fmt.Sprintf("%s-%s Pact", npc.name, g.countries[otherID-1].name)
			if al := g.formAlliance(pactName, npcID, otherID); al != nil {
				g.setStatus(fmt.Sprintf("%s formed %s!", npc.name, al.name))
				return
			}
		}
	}
	otherID := aliveNPCs[rand.IntN(len(aliveNPCs))]
	if otherID != npcID && !g.areAllies(npcID, otherID) && !g.atWar(npcID, otherID) {
		delta := 8
		if rand.IntN(2) == 0 {
			delta = -8
		}
		g.changeRelation(npcID, otherID, delta)
	}
}

func (g *Game) expand() {
	w, h := g.world.Width, g.world.Height
	for n, c := range g.countries {
		id := uint16(n + 1)
		if c.pixels == 0 || !g.hasWars(id) || len(c.warFront) == 0 {
			continue
		}
		baseAtk := float64(c.effectiveStrength())
		tempo := 0.38 * (1.0 + 0.35*math.Max(-0.5, c.momentum))
		for k := min(len(c.warFront)/2+4, 650); k > 0 && len(c.warFront) > 0; k-- {
			j := rand.IntN(len(c.warFront))
			i := c.warFront[j]
			c.warFront[j] = c.warFront[len(c.warFront)-1]
			c.warFront = c.warFront[:len(c.warFront)-1]
			g.frontFlags[i] &^= flagWarFront
			if g.owner[i] != id {
				continue
			}
			x, y := i%w, i/w
			localAtk := g.getLocalForce(id, x, y)
			atkBase := baseAtk * (1.0 + 0.16*math.Min(localAtk, 10.0))

			keepWar := false
			try := func(nb int) {
				if g.world.Terrain[nb] != terrainLand {
					return
				}
				o := g.owner[nb]
				if o == 0 || o == id || !g.atWar(id, o) {
					return
				}
				keepWar = true
				atk := atkBase
				if id == g.playerID && g.targetProvID != 0 && g.provinceOf[nb] == g.targetProvID {
					atk *= 1.35
				}
				defCountry := g.countries[o-1]
				nx, ny := nb%w, nb/w
				localDef := g.getLocalForce(o, nx, ny)
				halfCov := g.getHalfCoverage(o, nx, ny)
				localFactor := 0.50 + 0.16*math.Min(localDef, 10.0)
				halfFactor := 0.55 + 0.45*halfCov
				def := float64(defCountry.effectiveDefense()) * localFactor * halfFactor
				a2, d2 := atk*atk, def*def
				if rand.Float64() < tempo*(a2/(a2+d2)) {
					g.capture(c, id, nb, atk, def)
				}
			}
			if x > 0 {
				try(i - 1)
			}
			if x < w-1 {
				try(i + 1)
			}
			if y > 0 {
				try(i - w)
			}
			if y < h-1 {
				try(i + w)
			}
			if keepWar {
				g.addWarFront(c, i)
			}
		}
	}
}

func (g *Game) minScale() float64 {
	return math.Min(float64(g.screenW)/float64(g.world.Width), float64(g.screenH)/float64(g.world.Height))
}

func (g *Game) clamp() {
	g.scale = math.Min(maxScale, math.Max(g.minScale(), g.scale))
	mw, mh := float64(g.world.Width)*g.scale, float64(g.world.Height)*g.scale
	sw, sh := float64(g.screenW), float64(g.screenH)
	if mw <= sw {
		g.offX = (sw - mw) / 2
	} else {
		g.offX = math.Min(0, math.Max(sw-mw, g.offX))
	}
	if mh <= sh {
		g.offY = (sh - mh) / 2
	} else {
		g.offY = math.Min(0, math.Max(sh-mh, g.offY))
	}
}

func (g *Game) zoomAt(px, py, factor float64) {
	newScale := math.Min(maxScale, math.Max(g.minScale(), g.scale*factor))
	wx, wy := (px-g.offX)/g.scale, (py-g.offY)/g.scale
	g.scale = newScale
	g.offX, g.offY = px-wx*g.scale, py-wy*g.scale
}

func (g *Game) menuScenarioBtnRect() uiRect {
	if g.isMobile {
		w := min(g.screenW-32, 560)
		h := 86
		return uiRect{(g.screenW - w) / 2, g.screenH/2 - h/2, w, h}
	}
	return uiRect{g.screenW/2 - 210, g.screenH/2 - 25, 420, 50}
}

func (g *Game) countriesBtnRect() uiRect {
	if g.isMobile {
		bw := min(118, max(76, (g.screenW-36)/3))
		mw := min(128, max(80, (g.screenW-36)/3))
		return uiRect{g.screenW - 12 - mw - 8 - bw - 8 - bw, 10, bw, 46}
	}
	return uiRect{g.screenW - 318, 12, 94, 30}
}

func (g *Game) regionsBtnRect() uiRect {
	if g.isMobile {
		bw := min(118, max(76, (g.screenW-36)/3))
		mw := min(128, max(80, (g.screenW-36)/3))
		return uiRect{g.screenW - 12 - mw - 8 - bw, 10, bw, 46}
	}
	return uiRect{g.screenW - 218, 12, 94, 30}
}

func (g *Game) menuBtnRect() uiRect {
	if g.isMobile {
		mw := min(128, max(80, (g.screenW-36)/3))
		return uiRect{g.screenW - 12 - mw, 10, mw, 46}
	}
	return uiRect{g.screenW - 114, 12, 102, 30}
}

func (g *Game) zoomInBtnRect() uiRect {
	return uiRect{g.screenW - 64, g.screenH/2 - 62, 52, 52}
}

func (g *Game) zoomOutBtnRect() uiRect {
	return uiRect{g.screenW - 64, g.screenH/2 + 2, 52, 52}
}

func (g *Game) startBtnRect() uiRect {
	if g.isMobile {
		w := min(210, max(130, g.screenW/3))
		return uiRect{g.screenW - w - 14, g.screenH - 88, w, 74}
	}
	return uiRect{g.screenW - 186, g.screenH - 74, 170, 56}
}

func (g *Game) selectCols() int {
	if g.isMobile {
		return min(4, max(2, (g.screenW-240)/165))
	}
	return min(4, max(1, len(g.countries)))
}

func (g *Game) selectPanelRect() uiRect {
	cols := g.selectCols()
	rows := (len(g.countries) + cols - 1) / cols
	btnH, gapY, headerH := 60, 10, 78
	colW := 188
	sb := g.startBtnRect()
	rightReserve := 204
	if g.isMobile {
		btnH, gapY, headerH = 72, 10, 82
		colW = 192
		rightReserve = sb.w + 30
	}
	maxAllowedW := max(280, g.screenW-rightReserve-16)
	w := min(maxAllowedW, cols*colW+40)
	h := headerH + rows*(btnH+gapY)
	x := (g.screenW - w) / 2
	if x+w > g.screenW-rightReserve {
		x = max(12, g.screenW-rightReserve-w)
	}
	return uiRect{x, g.screenH - h - 14, w, h}
}

func (g *Game) selectCountryBtnRect(idx int) uiRect {
	p := g.selectPanelRect()
	cols := g.selectCols()
	btnH, gapX, gapY := 60, 10, 10
	if g.isMobile {
		btnH = 72
	}
	btnW := min(182, (p.w-28-(cols-1)*gapX)/cols)
	totalW := cols*btnW + (cols-1)*gapX
	startX := p.x + (p.w-totalW)/2
	return uiRect{startX + (idx%cols)*(btnW+gapX), p.y + 62 + (idx/cols)*(btnH+gapY), btnW, btnH}
}

func (g *Game) diplomacyPanelRect() uiRect {
	if g.isMobile {
		w := min(450, max(300, g.screenW-24))
		return uiRect{12, g.screenH - 314, w, 302}
	}
	return uiRect{16, g.screenH - 294, 412, 278}
}

func (g *Game) diplomacyWarBtnRect() uiRect {
	p := g.diplomacyPanelRect()
	if g.isMobile {
		bw := (p.w - 42) / 2
		return uiRect{p.x + 14, p.y + 194, bw, 44}
	}
	return uiRect{p.x + 16, p.y + 194, 182, 34}
}

func (g *Game) diplomacyAllyBtnRect() uiRect {
	p := g.diplomacyPanelRect()
	if g.isMobile {
		bw := (p.w - 42) / 2
		return uiRect{p.x + 28 + bw, p.y + 194, bw, 44}
	}
	return uiRect{p.x + 212, p.y + 194, 184, 34}
}

func (g *Game) diplomacyImproveBtnRect() uiRect {
	p := g.diplomacyPanelRect()
	if g.isMobile {
		return uiRect{p.x + 14, p.y + 246, p.w - 28, 42}
	}
	return uiRect{p.x + 16, p.y + 234, 380, 30}
}

func (g *Game) diplomacyLeaveOwnBtnRect() uiRect {
	p := g.diplomacyPanelRect()
	if g.isMobile {
		return uiRect{p.x + 14, p.y + 242, p.w - 28, 46}
	}
	return uiRect{p.x + 16, p.y + 230, 380, 34}
}

func (g *Game) peacePanelRect() uiRect {
	if g.isMobile {
		w := min(480, max(310, g.screenW-24))
		return uiRect{12, g.screenH - 252, w, 240}
	}
	return uiRect{16, g.screenH - 224, 444, 208}
}

func (g *Game) peaceToolBtnRect(idx int) uiRect {
	p := g.peacePanelRect()
	if g.isMobile {
		bw := (p.w - 40) / 3
		return uiRect{p.x + 12 + idx*(bw+8), p.y + 90, bw, 40}
	}
	return uiRect{p.x + 16 + idx*140, p.y + 92, 132, 28}
}

func (g *Game) peaceBrushSizeRect(idx int) uiRect {
	p := g.peacePanelRect()
	if g.isMobile {
		bw := (p.w - 110) / 4
		return uiRect{p.x + 76 + idx*(bw+6), p.y + 136, bw, 34}
	}
	return uiRect{p.x + 84 + idx*66, p.y + 126, 58, 24}
}

func (g *Game) peaceSendBtnRect() uiRect {
	p := g.peacePanelRect()
	if g.isMobile {
		w := int(float64(p.w-36) * 0.60)
		return uiRect{p.x + 12, p.y + 180, w, 46}
	}
	return uiRect{p.x + 16, p.y + 158, 236, 36}
}

func (g *Game) peaceCancelBtnRect() uiRect {
	p := g.peacePanelRect()
	if g.isMobile {
		w1 := int(float64(p.w-36) * 0.60)
		w2 := (p.w - 36) - w1
		return uiRect{p.x + 24 + w1, p.y + 180, w2, 46}
	}
	return uiRect{p.x + 264, p.y + 158, 164, 36}
}

var peaceBrushSizes = [4]int{1, 5, 10, 20}

func (g *Game) handleUIClick(mx, my int) bool {
	if g.menuBtnRect().contains(mx, my) {
		g.resetToMenu()
		return true
	}
	if g.countriesBtnRect().contains(mx, my) {
		if g.viewMode != viewCountries {
			g.viewMode = viewCountries
			g.redrawMapColors()
		}
		return true
	}
	if g.regionsBtnRect().contains(mx, my) {
		if g.viewMode != viewRegions {
			g.viewMode = viewRegions
			g.redrawMapColors()
		}
		return true
	}
	if g.isMobile {
		if g.zoomInBtnRect().contains(mx, my) {
			g.zoomAt(float64(g.screenW)/2, float64(g.screenH)/2, 1.35)
			g.clamp()
			return true
		}
		if g.zoomOutBtnRect().contains(mx, my) {
			g.zoomAt(float64(g.screenW)/2, float64(g.screenH)/2, 1/1.35)
			g.clamp()
			return true
		}
	}

	if g.state == stateSelectCountry {
		if g.startBtnRect().contains(mx, my) {
			if g.playerID == 0 {
				g.setStatus("Select a country first!")
			} else {
				g.startPlaying()
			}
			return true
		}
		for idx := range g.countries {
			if g.selectCountryBtnRect(idx).contains(mx, my) {
				g.choosePlayerCountry(uint16(idx + 1))
				return true
			}
		}
		return g.selectPanelRect().contains(mx, my)
	}

	if g.state == statePlaying {
		if g.peaceMode {
			for idx := 0; idx < 3; idx++ {
				if g.peaceToolBtnRect(idx).contains(mx, my) {
					g.peaceBrush = idx
					return true
				}
			}
			for idx, sz := range peaceBrushSizes {
				if g.peaceBrushSizeRect(idx).contains(mx, my) {
					g.peaceBrushRadius = sz
					return true
				}
			}
			if g.peaceSendBtnRect().contains(mx, my) {
				ok, reason, _, _ := g.evaluatePeaceOffer()
				if ok {
					g.applyPeaceTreaty()
				} else {
					g.setStatus(reason)
				}
				return true
			}
			if g.peaceCancelBtnRect().contains(mx, my) {
				g.closePeaceMode()
				g.setStatus("Peace negotiation cancelled. War continues!")
				return true
			}
			return g.peacePanelRect().contains(mx, my)
		}

		if g.selectedID != 0 {
			sel := g.countries[g.selectedID-1]
			if g.selectedID == g.playerID {
				if al := g.countryAlliance(g.playerID); al != nil && g.diplomacyLeaveOwnBtnRect().contains(mx, my) {
					name := al.name
					g.leaveAlliance(g.playerID)
					g.setStatus(fmt.Sprintf("You left %s.", name))
					return true
				}
				return g.diplomacyPanelRect().contains(mx, my)
			}

			if sel.pixels > 0 {
				if g.diplomacyWarBtnRect().contains(mx, my) {
					if g.atWar(g.playerID, g.selectedID) {
						g.openPeaceMode(g.selectedID)
					} else if g.areAllies(g.playerID, g.selectedID) {
						g.setStatus("Cannot declare war on an ally! Leave alliance first.")
					} else {
						g.declareWarWithAllies(g.playerID, g.selectedID)
						if g.viewMode == viewRegions && g.selectedProvID != 0 {
							g.setTargetProvince(g.selectedProvID)
							g.setStatus(fmt.Sprintf("War declared on %s! Targeting region: %s", sel.name, g.provinces[g.selectedProvID-1].name))
						}
					}
					return true
				}

				if g.diplomacyAllyBtnRect().contains(mx, my) {
					if g.atWar(g.playerID, g.selectedID) && g.viewMode == viewRegions && g.selectedProvID != 0 {
						if g.targetProvID == g.selectedProvID {
							g.setTargetProvince(0)
							g.setStatus("Cleared region attack target.")
						} else {
							g.setTargetProvince(g.selectedProvID)
							g.setStatus(fmt.Sprintf("Focusing attack on %s!", g.provinces[g.selectedProvID-1].name))
						}
					} else {
						g.handleAllianceAction(sel)
					}
					return true
				}

				if !g.atWar(g.playerID, g.selectedID) && g.diplomacyImproveBtnRect().contains(mx, my) {
					if g.improveCooldown[g.selectedID] > g.tick {
						rem := (g.improveCooldown[g.selectedID] - g.tick + 59) / 60
						g.setStatus(fmt.Sprintf("Wait %ds before improving relations with %s again.", rem, sel.name))
					} else {
						g.changeRelation(g.playerID, g.selectedID, 15)
						g.improveCooldown[g.selectedID] = g.tick + 180
						g.setStatus(fmt.Sprintf("Relations with %s improved (%+d).", sel.name, g.getRelation(g.playerID, g.selectedID)))
					}
					return true
				}
			}
			return g.diplomacyPanelRect().contains(mx, my)
		}
	}
	return false
}

func (g *Game) handleAllianceAction(sel *Country) {
	if g.areAllies(g.playerID, g.selectedID) {
		al := g.countryAlliance(g.playerID)
		name := al.name
		g.leaveAlliance(g.playerID)
		g.setStatus(fmt.Sprintf("You left %s.", name))
		return
	}
	targetAl := g.countryAlliance(g.selectedID)
	playerAl := g.countryAlliance(g.playerID)
	if targetAl != nil {
		if playerAl != nil {
			g.setStatus(fmt.Sprintf("Leave %s before joining %s!", playerAl.name, targetAl.name))
			return
		}
		ok, reason := g.canJoinAlliance(g.playerID, targetAl)
		if !ok {
			g.setStatus(fmt.Sprintf("%s rejected you: %s!", targetAl.name, reason))
			return
		}
		g.joinAlliance(g.playerID, targetAl)
		g.setStatus(fmt.Sprintf("You joined %s!", targetAl.name))
		return
	}
	if playerAl != nil {
		ok, reason := g.canJoinAlliance(g.selectedID, playerAl)
		if !ok {
			g.setStatus(fmt.Sprintf("%s refused to join %s: %s!", sel.name, playerAl.name, reason))
			return
		}
		g.joinAlliance(g.selectedID, playerAl)
		g.setStatus(fmt.Sprintf("%s joined %s!", sel.name, playerAl.name))
		return
	}
	if g.atWar(g.playerID, g.selectedID) {
		g.setStatus("Make peace first before forming an alliance!")
		return
	}
	if rel := g.getRelation(g.playerID, g.selectedID); rel < 0 {
		g.setStatus(fmt.Sprintf("%s rejected alliance (bad relation: %d)!", sel.name, rel))
		return
	}
	pactName := fmt.Sprintf("%s-%s Pact", g.countries[g.playerID-1].name, sel.name)
	if al := g.formAlliance(pactName, g.playerID, g.selectedID); al != nil {
		g.setStatus(fmt.Sprintf("Formed %s!", al.name))
	}
}

func (g *Game) choosePlayerCountry(id uint16) {
	g.playerID = id
	if g.isMobile {
		g.setStatus(fmt.Sprintf("Selected %s. Tap START to begin!", g.countries[id-1].name))
	} else {
		g.setStatus(fmt.Sprintf("Selected %s. Click START in the bottom-right to begin!", g.countries[id-1].name))
	}
}

func (g *Game) startPlaying() {
	if g.playerID == 0 {
		return
	}
	g.selectedID = 0
	g.setSelectedProvince(0)
	g.peaceMode = false
	g.state = statePlaying
	g.setStatus(fmt.Sprintf("Playing as %s. Switch between Countries & Regions at top-right.", g.countries[g.playerID-1].name))
}

func (g *Game) handleMapClick(mx, my int) {
	px := int(math.Floor((float64(mx) - g.offX) / g.scale))
	py := int(math.Floor((float64(my) - g.offY) / g.scale))
	if px < 0 || py < 0 || px >= g.world.Width || py >= g.world.Height {
		if g.state == statePlaying {
			g.selectedID = 0
			g.setSelectedProvince(0)
		}
		return
	}
	idx := py*g.world.Width + px
	o := g.owner[idx]
	if g.state == stateSelectCountry {
		if o != 0 {
			g.choosePlayerCountry(o)
		}
		return
	}
	if g.state == statePlaying {
		g.selectedID = o
		g.setSelectedProvince(g.provinceOf[idx])
	}
}

func (g *Game) handleTouchInput() bool {
	hadTouch := len(g.touches) > 0

	// 1. Newly pressed touches
	g.touchBuf = inpututil.AppendJustPressedTouchIDs(g.touchBuf[:0])
	for _, id := range g.touchBuf {
		g.isMobile = true
		hadTouch = true
		x, y := ebiten.TouchPosition(id)
		onUI := g.handleUIClick(x, y)
		if !onUI && g.peaceMode && g.peaceBrush != brushPan && len(g.touches) == 0 {
			g.touchPainting = true
			px := int(math.Floor((float64(x) - g.offX) / g.scale))
			py := int(math.Floor((float64(y) - g.offY) / g.scale))
			g.lastPaintX, g.lastPaintY = px, py
			claim := g.playerID
			if g.peaceBrush == brushCede {
				claim = g.peaceTargetID
			}
			g.paintPeacePixel(px, py, claim)
		}
		g.touches[id] = &touchPoint{
			currX: x, currY: y, prevX: x, prevY: y, startedOnUI: onUI,
		}
	}

	// 2. Active touches (update positions & process 1-finger pan/paint or 2-finger pinch)
	var mapTouches []*touchPoint
	g.touchBuf = ebiten.AppendTouchIDs(g.touchBuf[:0])
	for _, id := range g.touchBuf {
		tp, ok := g.touches[id]
		if !ok {
			continue
		}
		x, y := ebiten.TouchPosition(id)
		tp.prevX, tp.prevY = tp.currX, tp.currY
		tp.currX, tp.currY = x, y
		if !tp.startedOnUI {
			mapTouches = append(mapTouches, tp)
		}
	}

	if len(mapTouches) >= 2 {
		g.touchPainting = false
		t0, t1 := mapTouches[0], mapTouches[1]
		t0.movedDist, t1.movedDist = 999, 999
		dist := math.Hypot(float64(t1.currX-t0.currX), float64(t1.currY-t0.currY))
		midX := float64(t0.currX+t1.currX) / 2
		midY := float64(t0.currY+t1.currY) / 2
		if g.pinchActive && g.pinchPrevDist > 12 && dist > 12 {
			g.offX += midX - g.pinchPrevMidX
			g.offY += midY - g.pinchPrevMidY
			g.zoomAt(midX, midY, dist/g.pinchPrevDist)
		}
		g.pinchPrevDist = dist
		g.pinchPrevMidX, g.pinchPrevMidY = midX, midY
		g.pinchActive = true
	} else if len(mapTouches) == 1 {
		g.pinchActive = false
		tp := mapTouches[0]
		dx, dy := float64(tp.currX-tp.prevX), float64(tp.currY-tp.prevY)
		tp.movedDist += math.Hypot(dx, dy)
		if g.peaceMode && g.peaceBrush != brushPan && g.touchPainting {
			px := int(math.Floor((float64(tp.currX) - g.offX) / g.scale))
			py := int(math.Floor((float64(tp.currY) - g.offY) / g.scale))
			claim := g.playerID
			if g.peaceBrush == brushCede {
				claim = g.peaceTargetID
			}
			g.paintPeaceStroke(g.lastPaintX, g.lastPaintY, px, py, claim)
			g.lastPaintX, g.lastPaintY = px, py
		} else {
			g.offX += dx
			g.offY += dy
		}
	} else {
		g.pinchActive = false
	}

	// 3. Released touches (tap detection)
	for id, tp := range g.touches {
		if inpututil.IsTouchJustReleased(id) {
			hadTouch = true
			if !tp.startedOnUI && tp.movedDist < 14 && !g.peaceMode {
				g.handleMapClick(tp.currX, tp.currY)
			}
			g.touchPainting = false
			g.pinchActive = false
			delete(g.touches, id)
		}
	}

	g.clamp()
	return hadTouch
}

func (g *Game) handleCameraInput(mx, my int) {
	_, wheel := ebiten.Wheel()
	if wheel != 0 {
		g.zoomAt(float64(mx), float64(my), math.Pow(1.2, wheel))
	}

	px := int(math.Floor((float64(mx) - g.offX) / g.scale))
	py := int(math.Floor((float64(my) - g.offY) / g.scale))

	if g.peaceMode {
		if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) {
			if g.handleUIClick(mx, my) {
				g.dragging = false
				g.peacePainting = false
				g.ignoreReleaseClick = true
			} else if g.peaceBrush == brushPan {
				g.dragging = true
				g.peacePainting = false
				g.ignoreReleaseClick = false
				g.lastX, g.lastY = mx, my
			} else {
				g.peacePainting = true
				g.dragging = false
				g.lastPaintX, g.lastPaintY = px, py
				claim := g.playerID
				if g.peaceBrush == brushCede {
					claim = g.peaceTargetID
				}
				g.paintPeacePixel(px, py, claim)
			}
		}

		if g.peacePainting && ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft) {
			claim := g.playerID
			if g.peaceBrush == brushCede {
				claim = g.peaceTargetID
			}
			g.paintPeaceStroke(g.lastPaintX, g.lastPaintY, px, py, claim)
			g.lastPaintX, g.lastPaintY = px, py
		} else if !ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft) {
			g.peacePainting = false
		}

		if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight) && !g.peacePanelRect().contains(mx, my) {
			g.lastPaintX, g.lastPaintY = px, py
			g.paintPeacePixel(px, py, g.peaceTargetID)
		} else if ebiten.IsMouseButtonPressed(ebiten.MouseButtonRight) && !g.peacePanelRect().contains(mx, my) {
			g.paintPeaceStroke(g.lastPaintX, g.lastPaintY, px, py, g.peaceTargetID)
			g.lastPaintX, g.lastPaintY = px, py
		}

		panHeld := ebiten.IsMouseButtonPressed(ebiten.MouseButtonMiddle) ||
			(g.peaceBrush == brushPan && ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft) && !g.ignoreReleaseClick)
		if panHeld {
			if g.dragging {
				g.offX += float64(mx - g.lastX)
				g.offY += float64(my - g.lastY)
			}
			g.dragging = true
			g.lastX, g.lastY = mx, my
		} else {
			g.dragging = false
		}
		if inpututil.IsMouseButtonJustReleased(ebiten.MouseButtonLeft) {
			g.ignoreReleaseClick = false
		}
	} else {
		if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) {
			if g.handleUIClick(mx, my) {
				g.dragging = false
				g.ignoreReleaseClick = true
			} else {
				g.dragging = true
				g.ignoreReleaseClick = false
				g.movedDist = 0
				g.lastX, g.lastY = mx, my
			}
		}
		leftHeld := ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft) && !g.ignoreReleaseClick
		midHeld := ebiten.IsMouseButtonPressed(ebiten.MouseButtonMiddle)
		if leftHeld || midHeld {
			if g.dragging {
				dx, dy := float64(mx-g.lastX), float64(my-g.lastY)
				g.offX += dx
				g.offY += dy
				g.movedDist += math.Hypot(dx, dy)
			}
			g.dragging = true
			g.lastX, g.lastY = mx, my
		} else {
			g.dragging = false
		}
		if inpututil.IsMouseButtonJustReleased(ebiten.MouseButtonLeft) {
			if !g.ignoreReleaseClick && g.movedDist < 6 {
				g.handleMapClick(mx, my)
			}
			g.ignoreReleaseClick = false
		}
	}

	step := 14.0
	if ebiten.IsKeyPressed(ebiten.KeyArrowLeft) || ebiten.IsKeyPressed(ebiten.KeyA) {
		g.offX += step
	}
	if ebiten.IsKeyPressed(ebiten.KeyArrowRight) || ebiten.IsKeyPressed(ebiten.KeyD) {
		g.offX -= step
	}
	if ebiten.IsKeyPressed(ebiten.KeyArrowUp) || ebiten.IsKeyPressed(ebiten.KeyW) {
		g.offY += step
	}
	if ebiten.IsKeyPressed(ebiten.KeyArrowDown) || ebiten.IsKeyPressed(ebiten.KeyS) {
		g.offY -= step
	}
	cx, cy := float64(g.screenW)/2, float64(g.screenH)/2
	if ebiten.IsKeyPressed(ebiten.KeyEqual) || ebiten.IsKeyPressed(ebiten.KeyNumpadAdd) {
		g.zoomAt(cx, cy, 1.04)
	}
	if ebiten.IsKeyPressed(ebiten.KeyMinus) || ebiten.IsKeyPressed(ebiten.KeyNumpadSubtract) {
		g.zoomAt(cx, cy, 1/1.04)
	}
	g.clamp()
}

func (g *Game) Update() error {
	if g.screenW == 0 || g.screenH == 0 {
		return nil
	}
	if !g.fitted {
		g.scale = g.minScale()
		g.fitted = true
	}
	if g.statusTimer > 0 {
		g.statusTimer--
	}
	if !g.totalVictory && g.winTimer > 0 {
		g.winTimer--
	}
	mx, my := ebiten.CursorPosition()
	if g.state == stateMenu {
		r := g.menuScenarioBtnRect()
		tapped := false
		g.touchBuf = inpututil.AppendJustPressedTouchIDs(g.touchBuf[:0])
		for _, id := range g.touchBuf {
			g.isMobile = true
			tx, ty := ebiten.TouchPosition(id)
			if r.contains(tx, ty) {
				tapped = true
			}
		}
		if inpututil.IsKeyJustPressed(ebiten.KeyEnter) || tapped ||
			(inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) && r.contains(mx, my)) {
			g.startScenario(scenarios[0])
		}
		return nil
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		if g.peaceMode {
			g.closePeaceMode()
		} else if g.selectedID != 0 || g.selectedProvID != 0 {
			g.selectedID = 0
			g.setSelectedProvince(0)
		}
	}
	if g.state == stateSelectCountry && g.playerID != 0 && inpututil.IsKeyJustPressed(ebiten.KeyEnter) {
		g.startPlaying()
		return nil
	}

	usedTouch := g.handleTouchInput()
	if !usedTouch && len(g.touches) == 0 {
		g.handleCameraInput(mx, my)
	}

	if g.state == stateSelectCountry || g.peaceMode {
		return nil
	}

	g.tick++
	if !g.isMobile && inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight) {
		px := int(math.Floor((float64(mx) - g.offX) / g.scale))
		py := int(math.Floor((float64(my) - g.offY) / g.scale))
		if px >= 0 && py >= 0 && px < g.world.Width && py < g.world.Height {
			g.spawn(py*g.world.Width + px)
		}
	}
	g.updateWarDynamics()
	g.updateNPCDiplomacy()
	g.updateBalls()
	g.updateBallForces()
	g.expand()
	g.checkWarCollapses()
	if g.tick%15 == 0 {
		g.refreshCountryAnchors()
	}
	return nil
}

func drawButton(screen *ebiten.Image, r uiRect, bg, border color.RGBA, label string) {
	vector.DrawFilledRect(screen, float32(r.x), float32(r.y), float32(r.w), float32(r.h), border, false)
	vector.DrawFilledRect(screen, float32(r.x+2), float32(r.y+2), float32(r.w-4), float32(r.h-4), bg, false)
	ebitenutil.DebugPrintAt(screen, label, r.x+(r.w-len(label)*6)/2, r.y+(r.h-16)/2)
}

func wrapLines(s string, maxChars, maxLines int) []string {
	if len(s) <= maxChars || maxLines <= 1 {
		if len(s) > maxChars {
			return []string{s[:maxChars-3] + "..."}
		}
		return []string{s}
	}
	var lines []string
	rest := s
	for len(rest) > 0 && len(lines) < maxLines {
		if len(rest) <= maxChars {
			lines = append(lines, rest)
			break
		}
		if len(lines) == maxLines-1 {
			lines = append(lines, rest[:maxChars-3]+"...")
			break
		}
		cut := strings.LastIndex(rest[:maxChars], ", ")
		if cut <= 0 {
			cut = maxChars
		} else {
			cut += 2
		}
		lines = append(lines, strings.TrimSpace(rest[:cut]))
		rest = strings.TrimSpace(rest[cut:])
	}
	return lines
}

func (g *Game) drawCountryLabels(screen *ebiten.Image) {
	for idx, c := range g.countries {
		if c.pixels == 0 {
			continue
		}
		sx, sy := int(g.offX+c.labelX*g.scale), int(g.offY+c.labelY*g.scale)
		if sx < -100 || sy < -50 || sx > g.screenW+100 || sy > g.screenH+50 {
			continue
		}
		label := c.name
		id := uint16(idx + 1)
		if id == g.playerID {
			if g.state == stateSelectCountry {
				label += " (Selected)"
			} else {
				label += " (You)"
			}
		}
		w := len(label)*6 + 10
		bx, by := sx-w/2, sy-24
		bg := color.RGBA{15, 20, 30, 190}
		if id == g.selectedID || (g.state == stateSelectCountry && id == g.playerID) {
			bg = color.RGBA{60, 110, 170, 230}
		}
		vector.DrawFilledRect(screen, float32(bx), float32(by), float32(w), 18, bg, false)
		ebitenutil.DebugPrintAt(screen, label, bx+5, by+1)
	}
}

func (g *Game) drawRegionLabels(screen *ebiten.Image) {
	for _, p := range g.provinces {
		if p.pixels == 0 {
			continue
		}
		show := p.id == g.selectedProvID || p.id == g.targetProvID ||
			(g.scale >= 1.3 && float64(p.pixels)*g.scale*g.scale >= 1400)
		if !show {
			continue
		}
		sx, sy := int(g.offX+p.labelX*g.scale), int(g.offY+p.labelY*g.scale)
		if sx < -120 || sy < -30 || sx > g.screenW+120 || sy > g.screenH+30 {
			continue
		}
		label := p.name
		bg := color.RGBA{16, 22, 34, 175}
		if p.id == g.selectedProvID {
			bg = color.RGBA{55, 100, 165, 225}
		}
		if p.id == g.targetProvID {
			label += " [TARGET]"
			bg = color.RGBA{180, 55, 35, 235}
		}
		w := len(label)*6 + 8
		vector.DrawFilledRect(screen, float32(sx-w/2), float32(sy-9), float32(w), 16, bg, false)
		ebitenutil.DebugPrintAt(screen, label, sx-w/2+4, sy-9)
	}
}

func (g *Game) drawSelectCountryUI(screen *ebiten.Image) {
	p := g.selectPanelRect()
	vector.DrawFilledRect(screen, float32(p.x), float32(p.y), float32(p.w), float32(p.h), color.RGBA{75, 105, 150, 255}, false)
	vector.DrawFilledRect(screen, float32(p.x+2), float32(p.y+2), float32(p.w-4), float32(p.h-4), color.RGBA{18, 25, 38, 235}, false)
	title := "CHOOSE YOUR COUNTRY"
	sub := "Click a country on the map or below, then click START:"
	if g.isMobile {
		sub = "Tap a country on the map or below, then tap START:"
	}
	ebitenutil.DebugPrintAt(screen, title, p.x+(p.w-len(title)*6)/2, p.y+12)
	ebitenutil.DebugPrintAt(screen, sub, p.x+(p.w-len(sub)*6)/2, p.y+34)

	for idx, c := range g.countries {
		r := g.selectCountryBtnRect(idx)
		id := uint16(idx + 1)
		border, bg := c.color, color.RGBA{32, 46, 72, 255}
		if id == g.playerID {
			border, bg = color.RGBA{255, 215, 80, 255}, color.RGBA{55, 82, 128, 255}
		}
		vector.DrawFilledRect(screen, float32(r.x), float32(r.y), float32(r.w), float32(r.h), border, false)
		vector.DrawFilledRect(screen, float32(r.x+2), float32(r.y+2), float32(r.w-4), float32(r.h-4), bg, false)

		tw, th := float64(c.tex.Bounds().Dx()), float64(c.tex.Bounds().Dy())
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
		op.GeoM.Scale(24/tw, 24/th)
		op.GeoM.Translate(float64(r.x+10), float64(r.y+r.h/2-12))
		screen.DrawImage(c.tex, op)

		ty := r.y + (r.h-50)/2
		ebitenutil.DebugPrintAt(screen, c.name, r.x+42, ty+2)
		ebitenutil.DebugPrintAt(screen, fmt.Sprintf("STR %d | DEF %d", c.baseStrength, c.baseDefense), r.x+42, ty+19)
		ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Peoples: %s", formatPeoples(c.peoples)), r.x+42, ty+35)
	}

	sb := g.startBtnRect()
	if g.playerID == 0 {
		drawButton(screen, sb, color.RGBA{52, 58, 70, 235}, color.RGBA{95, 105, 125, 255}, "START")
	} else {
		label := "START (" + g.countries[g.playerID-1].name + ")"
		if len(label) > 24 {
			label = "START"
		}
		drawButton(screen, sb, color.RGBA{40, 140, 68, 255}, color.RGBA{115, 225, 145, 255}, label)
	}
}

func (g *Game) drawDiplomacyPanel(screen *ebiten.Image) {
	if g.selectedID == 0 || int(g.selectedID) > len(g.countries) {
		return
	}
	sel := g.countries[g.selectedID-1]
	p := g.diplomacyPanelRect()
	vector.DrawFilledRect(screen, float32(p.x), float32(p.y), float32(p.w), float32(p.h), color.RGBA{75, 105, 150, 255}, false)
	vector.DrawFilledRect(screen, float32(p.x+2), float32(p.y+2), float32(p.w-4), float32(p.h-4), color.RGBA{18, 25, 38, 235}, false)

	tw, th := float64(sel.tex.Bounds().Dx()), float64(sel.tex.Bounds().Dy())
	op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	op.GeoM.Scale(28/tw, 28/th)
	op.GeoM.Translate(float64(p.x+16), float64(p.y+12))
	screen.DrawImage(sel.tex, op)

	header := sel.name
	if g.selectedID == g.playerID {
		header += " (Your Country)"
	}
	ebitenutil.DebugPrintAt(screen, header, p.x+54, p.y+12)
	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Territory: %d px | Peoples: %s (%.0f%%)",
		sel.pixels, formatPeoples(sel.peoples), sel.popRatio()*100), p.x+54, p.y+28)

	if g.viewMode == viewRegions && g.selectedProvID != 0 {
		pr := g.provinces[g.selectedProvID-1]
		held := g.provCount[[2]uint16{pr.id, g.selectedID}]
		ebitenutil.DebugPrintAt(screen, wrapLines(fmt.Sprintf("Region: %s (%s, %d/%d px)", pr.name, pr.kind, held, pr.pixels), 62, 1)[0], p.x+16, p.y+48)
	} else {
		ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Mode: Countries | MaxBalls: %d", sel.maxBalls()), p.x+16, p.y+48)
	}

	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("STR %d/%d  DEF %d/%d  MaxBalls:%d [%s]",
		sel.effectiveStrength(), sel.baseStrength, sel.effectiveDefense(), sel.baseDefense, sel.maxBalls(), sel.combatTag()), p.x+16, p.y+66)

	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Stamina: %3.0f%%", sel.stamina), p.x+16, p.y+86)
	barX, barY, barW, barH := float32(p.x+112), float32(p.y+88), float32(p.w-128), float32(10)
	vector.DrawFilledRect(screen, barX, barY, barW, barH, color.RGBA{45, 52, 65, 255}, false)
	barCol := color.RGBA{65, 185, 95, 255}
	if sel.stamina < 40 {
		barCol = color.RGBA{215, 70, 65, 255}
	} else if sel.stamina < 70 {
		barCol = color.RGBA{220, 170, 55, 255}
	}
	vector.DrawFilledRect(screen, barX, barY, barW*float32(sel.stamina/100.0), barH, barCol, false)

	al := g.countryAlliance(g.selectedID)
	alLine, alliesLine := "Alliance: None", "Allies: None"
	if al != nil {
		alLine = "Alliance: " + al.name
		var allyNames []string
		for _, m := range al.members {
			if m != g.selectedID && g.countries[m-1].pixels > 0 {
				allyNames = append(allyNames, g.countries[m-1].name)
			}
		}
		if len(allyNames) > 0 {
			alliesLine = "Allies: " + strings.Join(allyNames, ", ")
		}
	}
	ebitenutil.DebugPrintAt(screen, wrapLines(alLine, 62, 1)[0], p.x+16, p.y+106)
	ebitenutil.DebugPrintAt(screen, wrapLines(alliesLine, 62, 1)[0], p.x+16, p.y+122)

	badList := g.badRelationsList(g.selectedID)
	badText := "Bad Relations: None"
	if len(badList) > 0 {
		badText = "Bad Relations: " + strings.Join(badList, ", ")
	}
	for idx, line := range wrapLines(badText, 62, 2) {
		ebitenutil.DebugPrintAt(screen, line, p.x+16, p.y+138+idx*15)
	}

	if sel.pixels == 0 {
		ebitenutil.DebugPrintAt(screen, "Status: Defeated", p.x+16, p.y+172)
		return
	}
	if g.selectedID == g.playerID {
		var warNames []string
		for idx, other := range g.countries {
			if g.atWar(g.playerID, uint16(idx+1)) {
				warNames = append(warNames, other.name)
			}
		}
		if len(warNames) == 0 {
			ebitenutil.DebugPrintAt(screen, "Active Wars: None (At Peace)", p.x+16, p.y+172)
		} else {
			ebitenutil.DebugPrintAt(screen, wrapLines("At War: "+strings.Join(warNames, ", "), 62, 1)[0], p.x+16, p.y+172)
		}
		if al != nil {
			drawButton(screen, g.diplomacyLeaveOwnBtnRect(), color.RGBA{150, 95, 35, 255}, color.RGBA{225, 165, 85, 255}, "Leave "+al.name)
		}
		return
	}

	atWar := g.atWar(g.playerID, g.selectedID)
	rel := g.getRelation(g.playerID, g.selectedID)
	relLabel := "Neutral"
	if atWar {
		relLabel = "AT WAR"
	} else if g.areAllies(g.playerID, g.selectedID) {
		relLabel = "Allied"
	} else if rel <= -25 {
		relLabel = "Bad / Hostile"
	} else if rel >= 25 {
		relLabel = "Friendly"
	}
	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Relation with You: %+d (%s)", rel, relLabel), p.x+16, p.y+172)

	warBtn := g.diplomacyWarBtnRect()
	if atWar {
		drawButton(screen, warBtn, color.RGBA{42, 100, 160, 255}, color.RGBA{110, 175, 240, 255}, "Peace Negotiation")
	} else if g.areAllies(g.playerID, g.selectedID) {
		drawButton(screen, warBtn, color.RGBA{65, 72, 85, 255}, color.RGBA{110, 120, 140, 255}, "Allied")
	} else if g.viewMode == viewRegions && g.selectedProvID != 0 {
		drawButton(screen, warBtn, color.RGBA{175, 42, 36, 255}, color.RGBA{245, 105, 95, 255}, "Attack Region")
	} else {
		drawButton(screen, warBtn, color.RGBA{165, 38, 38, 255}, color.RGBA{235, 95, 95, 255}, "Declare War")
	}

	allyBtn := g.diplomacyAllyBtnRect()
	playerAl := g.countryAlliance(g.playerID)
	if atWar && g.viewMode == viewRegions && g.selectedProvID != 0 {
		if g.targetProvID == g.selectedProvID {
			drawButton(screen, allyBtn, color.RGBA{170, 75, 35, 255}, color.RGBA{240, 140, 85, 255}, "Clear Target")
		} else {
			drawButton(screen, allyBtn, color.RGBA{170, 95, 30, 255}, color.RGBA{245, 165, 70, 255}, "Focus Attack Here")
		}
	} else if g.areAllies(g.playerID, g.selectedID) {
		drawButton(screen, allyBtn, color.RGBA{150, 95, 35, 255}, color.RGBA{225, 165, 85, 255}, "Leave Alliance")
	} else if al != nil {
		label := "Join " + al.name
		if len(label) > 26 {
			label = "Join Alliance"
		}
		drawButton(screen, allyBtn, color.RGBA{40, 125, 85, 255}, color.RGBA{95, 200, 145, 255}, label)
	} else if playerAl != nil {
		drawButton(screen, allyBtn, color.RGBA{40, 125, 85, 255}, color.RGBA{95, 200, 145, 255}, "Invite to Alliance")
	} else {
		drawButton(screen, allyBtn, color.RGBA{40, 125, 85, 255}, color.RGBA{95, 200, 145, 255}, "Form Alliance")
	}

	if !atWar {
		impBtn := g.diplomacyImproveBtnRect()
		if g.improveCooldown[g.selectedID] > g.tick {
			rem := (g.improveCooldown[g.selectedID] - g.tick + 59) / 60
			drawButton(screen, impBtn, color.RGBA{48, 56, 72, 255}, color.RGBA{90, 105, 130, 255}, fmt.Sprintf("Improve Relations (wait %ds)", rem))
		} else {
			drawButton(screen, impBtn, color.RGBA{55, 85, 135, 255}, color.RGBA{120, 165, 230, 255}, "Improve Relations (+15)")
		}
	}
}

func (g *Game) drawPeaceUI(screen *ebiten.Image, mx, my int) {
	if !g.peaceMode || g.peaceTargetID == 0 {
		return
	}
	en := g.countries[g.peaceTargetID-1]
	p := g.peacePanelRect()

	if !g.isMobile && !p.contains(mx, my) && g.peaceBrush != brushPan {
		rad := float32(float64(g.peaceBrushRadius) * g.scale)
		bcol := color.RGBA{80, 235, 120, 150}
		if g.peaceBrush == brushCede {
			bcol = color.RGBA{245, 205, 65, 150}
		}
		fx, fy := float32(mx), float32(my)
		vector.DrawFilledRect(screen, fx-rad, fy-rad, rad*2, 1.5, bcol, false)
		vector.DrawFilledRect(screen, fx-rad, fy+rad, rad*2, 1.5, bcol, false)
		vector.DrawFilledRect(screen, fx-rad, fy-rad, 1.5, rad*2, bcol, false)
		vector.DrawFilledRect(screen, fx+rad, fy-rad, 1.5, rad*2, bcol, false)
	}

	vector.DrawFilledRect(screen, float32(p.x), float32(p.y), float32(p.w), float32(p.h), color.RGBA{115, 180, 240, 255}, false)
	vector.DrawFilledRect(screen, float32(p.x+2), float32(p.y+2), float32(p.w-4), float32(p.h-4), color.RGBA{16, 22, 34, 242}, false)

	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("PEACE NEGOTIATION - %s (PAUSED)", en.name), p.x+14, p.y+10)
	ebitenutil.DebugPrintAt(screen, fmt.Sprintf("Take: +%d px  |  Give: +%d px  |  Net: %+d px",
		g.peaceDemanded, g.peaceOffered, g.peaceDemanded-g.peaceOffered), p.x+14, p.y+30)

	ok, _, budget, enLoss := g.evaluatePeaceOffer()
	verdict := fmt.Sprintf("Stance: Likely to ACCEPT (Enemy lost %.0f%%, max: %+d px)", math.Max(0, enLoss)*100, budget)
	if !ok {
		verdict = fmt.Sprintf("Stance: Will REFUSE (Enemy lost %.0f%%, max: %+d px)", math.Max(0, enLoss)*100, budget)
	}
	ebitenutil.DebugPrintAt(screen, verdict, p.x+14, p.y+48)
	if g.isMobile {
		ebitenutil.DebugPrintAt(screen, "1-finger: Paint/Pan | 2-finger pinch: Zoom", p.x+14, p.y+68)
	} else {
		ebitenutil.DebugPrintAt(screen, "Left-drag: Use tool | Right-drag: Give | Middle/WASD: Pan", p.x+14, p.y+68)
	}

	toolNames := [3]string{"Take / Keep", "Give / Leave", "Pan Map"}
	for idx, name := range toolNames {
		r := g.peaceToolBtnRect(idx)
		bg, bd := color.RGBA{38, 48, 66, 255}, color.RGBA{90, 110, 140, 255}
		if g.peaceBrush == idx {
			bd = color.RGBA{255, 220, 95, 255}
			if idx == brushClaim {
				bg = color.RGBA{40, 125, 70, 255}
			} else if idx == brushCede {
				bg = color.RGBA{155, 115, 30, 255}
			} else {
				bg = color.RGBA{55, 95, 155, 255}
			}
		}
		drawButton(screen, r, bg, bd, name)
	}

	brushY := p.y + 130
	if g.isMobile {
		brushY = p.y + 145
	}
	ebitenutil.DebugPrintAt(screen, "Brush:", p.x+14, brushY)
	for idx, sz := range peaceBrushSizes {
		r := g.peaceBrushSizeRect(idx)
		bg, bd := color.RGBA{38, 48, 66, 255}, color.RGBA{90, 110, 140, 255}
		if g.peaceBrushRadius == sz {
			bg, bd = color.RGBA{55, 100, 165, 255}, color.RGBA{140, 200, 255, 255}
		}
		drawButton(screen, r, bg, bd, fmt.Sprintf("%dpx", sz))
	}

	if ok {
		drawButton(screen, g.peaceSendBtnRect(), color.RGBA{42, 132, 68, 255}, color.RGBA{110, 215, 135, 255}, "Send Peace Offer")
	} else {
		drawButton(screen, g.peaceSendBtnRect(), color.RGBA{125, 55, 45, 255}, color.RGBA{205, 105, 95, 255}, "Send Peace Offer")
	}
	drawButton(screen, g.peaceCancelBtnRect(), color.RGBA{70, 78, 92, 255}, color.RGBA{135, 145, 165, 255}, "Cancel")
}

func (g *Game) drawWinBanner(screen *ebiten.Image) {
	if !g.totalVictory && g.winTimer <= 0 {
		return
	}
	bw := max(360, max(len(g.winTitle)*6, len(g.winSub)*6)+40)
	bh := 64
	bx, by := (g.screenW-bw)/2, 82
	vector.DrawFilledRect(screen, float32(bx), float32(by), float32(bw), float32(bh), color.RGBA{240, 200, 70, 255}, false)
	vector.DrawFilledRect(screen, float32(bx+3), float32(by+3), float32(bw-6), float32(bh-6), color.RGBA{28, 78, 42, 240}, false)
	ebitenutil.DebugPrintAt(screen, g.winTitle, bx+(bw-len(g.winTitle)*6)/2, by+14)
	ebitenutil.DebugPrintAt(screen, g.winSub, bx+(bw-len(g.winSub)*6)/2, by+36)
}

func (g *Game) Draw(screen *ebiten.Image) {
	if g.state == stateMenu {
		screen.Fill(bgColor)
		r := g.menuScenarioBtnRect()
		title, sub := "COUNTRY BALL NEW AGE", "Select a Scenario:"
		hint := "Click scenario or press Enter"
		if g.isMobile {
			hint = "Tap scenario to start"
		}
		ebitenutil.DebugPrintAt(screen, title, g.screenW/2-len(title)*3, r.y-65)
		ebitenutil.DebugPrintAt(screen, sub, g.screenW/2-len(sub)*3, r.y-30)
		label := scenarios[0].Name + " (" + scenarios[0].Desc + ")"
		if len(label)*6+16 > r.w {
			label = scenarios[0].Name
		}
		drawButton(screen, r, color.RGBA{40, 70, 120, 255}, color.RGBA{100, 145, 210, 255}, label)
		ebitenutil.DebugPrintAt(screen, hint, g.screenW/2-len(hint)*3, r.y+r.h+20)
		return
	}

	screen.Fill(bgColor)
	g.renderer.Flush()
	g.renderer.Draw(screen, g.scale, g.offX, g.offY)
	g.drawBalls(screen)
	if g.viewMode == viewRegions {
		g.drawRegionLabels(screen)
	}
	g.drawCountryLabels(screen)

	if g.viewMode == viewCountries {
		drawButton(screen, g.countriesBtnRect(), color.RGBA{55, 105, 175, 245}, color.RGBA{130, 190, 255, 255}, "Countries")
		drawButton(screen, g.regionsBtnRect(), color.RGBA{38, 48, 66, 230}, color.RGBA{95, 115, 145, 255}, "Regions")
	} else {
		drawButton(screen, g.countriesBtnRect(), color.RGBA{38, 48, 66, 230}, color.RGBA{95, 115, 145, 255}, "Countries")
		drawButton(screen, g.regionsBtnRect(), color.RGBA{55, 105, 175, 245}, color.RGBA{130, 190, 255, 255}, "Regions")
	}
	drawButton(screen, g.menuBtnRect(), color.RGBA{45, 55, 75, 230}, color.RGBA{110, 130, 165, 255}, "Main Menu")

	if g.isMobile {
		drawButton(screen, g.zoomInBtnRect(), color.RGBA{38, 52, 76, 225}, color.RGBA{110, 150, 210, 255}, "+")
		drawButton(screen, g.zoomOutBtnRect(), color.RGBA{38, 52, 76, 225}, color.RGBA{110, 150, 210, 255}, "-")
	}

	if g.statusTimer > 0 && g.statusMsg != "" {
		w := len(g.statusMsg)*6 + 24
		sx := (g.screenW - w) / 2
		sy := 48
		if g.isMobile {
			sy = 64
		}
		vector.DrawFilledRect(screen, float32(sx), float32(sy), float32(w), 26, color.RGBA{20, 30, 48, 225}, false)
		ebitenutil.DebugPrintAt(screen, g.statusMsg, sx+12, sy+5)
	}

	g.drawWinBanner(screen)

	mx, my := ebiten.CursorPosition()
	px := int(math.Floor((float64(mx) - g.offX) / g.scale))
	py := int(math.Floor((float64(my) - g.offY) / g.scale))
	hover := "pixel: -"
	if !g.isMobile && px >= 0 && py >= 0 && px < g.world.Width && py < g.world.Height {
		i := py*g.world.Width + px
		r := g.world.Regions[g.world.RegionOf[i]]
		kind := "water"
		if r.Terrain == terrainLand {
			kind = "land"
		}
		if o := g.owner[i]; o != 0 {
			f, cov := g.getLocalForce(o, px, py), g.getHalfCoverage(o, px, py)
			regTag := ""
			if pid := g.provinceOf[i]; pid != 0 {
				regTag = " | " + g.provinces[pid-1].name
			}
			kind = fmt.Sprintf("%s%s (force %.1f, half %.0f%%)", g.countries[o-1].name, regTag, f, cov*100)
		}
		hover = fmt.Sprintf("pixel: %d,%d  %s (region #%d, %d px)", px, py, kind, r.ID, r.Pixels)
	}

	playingLine := ""
	if g.state == statePlaying && g.playerID != 0 {
		me := g.countries[g.playerID-1]
		alTag := "No Alliance"
		if al := g.countryAlliance(g.playerID); al != nil {
			alTag = al.name
		}
		playingLine = fmt.Sprintf("Playing as: %s (%s | Peoples %s | STR %d/%d | DEF %d/%d | Stamina %.0f%%)  |  ",
			me.name, alTag, formatPeoples(me.peoples), me.effectiveStrength(), me.baseStrength, me.effectiveDefense(), me.baseDefense, me.stamina)
	}
	if g.isMobile {
		info := fmt.Sprintf("%sFPS %.0f  zoom %.2fx\nPinch/+-: zoom  Drag: pan  Tap: select",
			playingLine, ebiten.ActualFPS(), g.scale)
		ebitenutil.DebugPrint(screen, info)
	} else {
		info := fmt.Sprintf(
			"%sFPS %.0f  zoom %.2fx  map %dx%d\n%s\nWheel/+/-: zoom  Drag/WASD/Arrows: pan  Left click: select  Right click: spawn country",
			playingLine, ebiten.ActualFPS(), g.scale, g.world.Width, g.world.Height, hover,
		)
		ebitenutil.DebugPrint(screen, info)
	}

	if g.state == stateSelectCountry {
		g.drawSelectCountryUI(screen)
		return
	}
	if g.peaceMode {
		g.drawPeaceUI(screen, mx, my)
		return
	}
	g.drawDiplomacyPanel(screen)
}

func (g *Game) Layout(w, h int) (int, int) {
	g.screenW, g.screenH = w, h
	return w, h
}

func main() {
	ebiten.SetWindowSize(1280, 720)
	ebiten.SetWindowTitle("Country Ball New Age")
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	if err := ebiten.RunGame(newGame()); err != nil {
		log.Fatal(err)
	}
}
