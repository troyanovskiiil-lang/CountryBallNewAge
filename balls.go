package main

import (
	"image"
	"image/color"
	"log"
	"math"
	"math/rand/v2"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

const (
	guardCell  = 16
	ballSpeed  = 0.45
	ballWarSpd = 0.75
	ballStay   = 360
)

type Nation struct {
	Name, Texture     string
	Aliases           []string
	Lon, Lat          float64
	Color             color.RGBA
	Strength, Defense int
	Peoples           int64
	Rings             [][]lonLat
}

type Scenario struct {
	Name, Desc string
	Nations    []Nation
}

var scenarios = []Scenario{
	{
		Name: "Pre-WW2 1938",
		Desc: "Central & Eastern Europe (1938)",
		Nations: []Nation{
			{
				Name: "Poland", Texture: "textures/polandball1938.png", Aliases: []string{"Poland"},
				Lon: 21.0, Lat: 52.2, Color: color.RGBA{230, 65, 90, 255},
				Strength: 45, Defense: 55, Peoples: 34_800_000, Rings: poland1938,
			},
			{
				Name: "Germany", Texture: "textures/german1938.png", Aliases: []string{"Germany", "German Reich"},
				Lon: 13.4, Lat: 52.5, Color: color.RGBA{85, 90, 95, 255},
				Strength: 92, Defense: 75, Peoples: 78_000_000, Rings: germany1938,
			},
			{
				Name: "USSR", Texture: "textures/ussr1938.png", Aliases: []string{"USSR", "Soviet Union", "Union of Soviet Socialist Republics"},
				Lon: 37.6, Lat: 55.75, Color: color.RGBA{155, 22, 22, 255},
				Strength: 78, Defense: 85, Peoples: 168_000_000, Rings: ussr1938,
			},
			{
				Name: "Estonia", Texture: "textures/estonia1938.png", Aliases: []string{"Estonia"},
				Lon: 24.75, Lat: 59.44, Color: color.RGBA{55, 155, 240, 255},
				Strength: 22, Defense: 32, Peoples: 1_130_000, Rings: estonia1938,
			},
			{
				Name: "Latvia", Texture: "textures/latvia1938.png", Aliases: []string{"Latvia"},
				Lon: 24.11, Lat: 56.95, Color: color.RGBA{150, 45, 110, 255},
				Strength: 26, Defense: 35, Peoples: 1_970_000, Rings: latvia1938,
			},
			{
				Name: "Lithuania", Texture: "textures/lithuania1938.png", Aliases: []string{"Lithuania"},
				Lon: 23.90, Lat: 54.90, Color: color.RGBA{215, 165, 45, 255},
				Strength: 28, Defense: 34, Peoples: 2_550_000, Rings: lithuania1938,
			},
			{
				Name: "Czechoslovakia", Texture: "textures/czechoslovacia1938.png", Aliases: []string{"Czechoslovakia", "Czecho-Slovakia"},
				Lon: 14.42, Lat: 50.08, Color: color.RGBA{45, 175, 175, 255},
				Strength: 38, Defense: 42, Peoples: 10_500_000, Rings: czechoslovakia1938,
			},
			{
				Name: "Free City of Danzig", Texture: "textures/gdansk1938.png", Aliases: []string{"Free City of Danzig", "Danzig"},
				Lon: 18.65, Lat: 54.35, Color: color.RGBA{235, 130, 45, 255},
				Strength: 10, Defense: 16, Peoples: 410_000, Rings: danzig1938,
			},
		},
	},
}

type Ball struct {
	owner     uint16
	x, y      float64
	tx, ty    int
	hasTarget bool
	arrived   bool
	wait      int
	hp        float64
}

type DeathPop struct {
	x, y  float64
	color color.RGBA
	age   int
}

func circleImage(c color.RGBA) *ebiten.Image {
	const n = 64
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			d := math.Hypot(float64(x)-31.5, float64(y)-31.5)
			if d < 30 {
				img.SetRGBA(x, y, c)
			} else if d < 32 {
				img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			}
		}
	}
	return ebiten.NewImageFromImage(img)
}

func loadBallTexture(path string, fallback color.RGBA) *ebiten.Image {
	img, _, err := ebitenutil.NewImageFromFile(path)
	if err != nil {
		log.Printf("missing texture %s (%v) - using fallback circle", path, err)
		return circleImage(fallback)
	}
	for img.Bounds().Dx() > 64 {
		w, h := img.Bounds().Dx()/2, img.Bounds().Dy()/2
		dst := ebiten.NewImage(w, h)
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
		op.GeoM.Scale(0.5, 0.5)
		dst.DrawImage(img, op)
		img = dst
	}
	return img
}

func (g *Game) hostileNear(i int, id uint16) bool {
	w, h := g.world.Width, g.world.Height
	x, y := i%w, i/w
	if x > 0 && g.atWar(id, g.owner[i-1]) {
		return true
	}
	if x < w-1 && g.atWar(id, g.owner[i+1]) {
		return true
	}
	if y > 0 && g.atWar(id, g.owner[i-w]) {
		return true
	}
	if y < h-1 && g.atWar(id, g.owner[i+w]) {
		return true
	}
	return false
}

func (g *Game) bordersTargetProvince(i int, id, targetProv uint16) bool {
	w, h := g.world.Width, g.world.Height
	x, y := i%w, i/w
	check := func(nb int) bool {
		return g.provinceOf[nb] == targetProv && g.atWar(id, g.owner[nb])
	}
	return (x > 0 && check(i-1)) || (x < w-1 && check(i+1)) || (y > 0 && check(i-w)) || (y < h-1 && check(i+w))
}

func (g *Game) addBall(id uint16) {
	c := g.countries[id-1]
	g.balls = append(g.balls, &Ball{owner: id, x: c.homeX, y: c.homeY, hp: 100.0})
}

func (g *Game) pickTarget(b *Ball) {
	c := g.countries[b.owner-1]
	if len(c.frontier) == 0 {
		return
	}
	if g.hasWars(b.owner) && len(c.warFront) > 0 {
		best, bestScore := -1, math.MaxFloat64
		samples := 6
		if b.owner == g.playerID && g.targetProvID != 0 {
			samples = 14
		}
		for t := 0; t < samples; t++ {
			i := c.warFront[rand.IntN(len(c.warFront))]
			if g.owner[i] != b.owner {
				continue
			}
			px, py := i%g.world.Width, i/g.world.Width
			dist := math.Hypot(float64(px)-b.x, float64(py)-b.y)
			friendly := g.getLocalForce(b.owner, px, py)
			score := dist - friendly*18.0
			if b.owner == g.playerID && g.targetProvID != 0 && g.bordersTargetProvince(i, b.owner, g.targetProvID) {
				score -= 450.0
			}
			if best < 0 || score < bestScore {
				best, bestScore = i, score
			}
		}
		if best >= 0 {
			b.tx, b.ty = best%g.world.Width, best/g.world.Width
			b.hasTarget = true
			return
		}
	}

	best := -1
	for t := 0; t < 8 && len(c.frontier) > 0; t++ {
		idx := rand.IntN(len(c.frontier))
		i := c.frontier[idx]
		if g.owner[i] != b.owner {
			c.frontier[idx] = c.frontier[len(c.frontier)-1]
			c.frontier = c.frontier[:len(c.frontier)-1]
			g.frontFlags[i] &^= flagFrontier
			continue
		}
		if best < 0 {
			best = i
		}
		if g.hostileNear(i, b.owner) {
			best = i
			break
		}
	}
	if best < 0 {
		return
	}
	b.tx, b.ty = best%g.world.Width, best/g.world.Width
	b.hasTarget = true
}

func (g *Game) updateBalls() {
	if cap(g.ballCounts) < len(g.countries)+1 {
		g.ballCounts = make([]int, len(g.countries)+1)
	} else {
		g.ballCounts = g.ballCounts[:len(g.countries)+1]
		clear(g.ballCounts)
	}
	for _, b := range g.balls {
		g.ballCounts[b.owner]++
	}

	if g.tick%120 == 0 {
		for n, c := range g.countries {
			id := uint16(n + 1)
			if c.pixels == 0 || c.peoples <= 0 {
				continue
			}
			popR := c.popRatio()
			if !g.hasWars(id) && g.tick%240 != 0 {
				continue
			}
			if (c.stamina < 30 || popR < 0.60) && g.tick%240 != 0 {
				continue
			}
			if popR < 0.30 && g.tick%480 != 0 {
				continue
			}
			if g.ballCounts[n+1] < c.maxBalls() {
				g.addBall(id)
				g.ballCounts[n+1]++
			}
		}
	}

	alivePops := g.deathPops[:0]
	for _, p := range g.deathPops {
		p.age++
		if p.age < 18 {
			alivePops = append(alivePops, p)
		}
	}
	g.deathPops = alivePops

	clear(g.ballCounts)
	w, h := g.world.Width, g.world.Height
	alive := g.balls[:0]
	for _, b := range g.balls {
		c := g.countries[b.owner-1]
		if c.pixels == 0 {
			continue
		}

		atWar := g.hasWars(b.owner)
		if atWar {
			bx, by := min(w-1, max(0, int(b.x))), min(h-1, max(0, int(b.y)))
			curOwner := g.owner[by*w+bx]
			enemyForce := g.getEnemyForceAt(b.owner, bx, by)
			dmg := 0.0
			if curOwner != 0 && curOwner != b.owner && g.atWar(b.owner, curOwner) {
				dmg += 1.6
			}
			if enemyForce > 0 {
				dmg += 0.14 + enemyForce*0.10
			} else if b.arrived && g.hostileNear(b.ty*w+b.tx, b.owner) {
				dmg += 0.12
			}
			if c.peoples <= 0 {
				dmg += 0.8
			}
			if dmg > 0 {
				defMod := 1.0 / (0.65 + 0.006*float64(c.effectiveDefense()))
				b.hp -= dmg * defMod
			}
		} else {
			b.hp = math.Min(100.0, b.hp+0.25)
		}

		if b.hp <= 0 {
			g.deathPops = append(g.deathPops, DeathPop{x: b.x, y: b.y, color: c.color})
			cas := max(200, c.startPeoples/3000)
			c.peoples = max(0, c.peoples-cas)
			continue
		}

		alive = append(alive, b)
		g.ballCounts[b.owner]++

		if b.arrived {
			if g.owner[b.ty*w+b.tx] != b.owner {
				b.arrived, b.hasTarget = false, false
				b.hp -= 25
				continue
			}
			b.wait--
			if atWar && !g.hostileNear(b.ty*w+b.tx, b.owner) {
				b.wait -= 4
			}
			if b.owner == g.playerID && g.targetProvID != 0 && !g.bordersTargetProvince(b.ty*w+b.tx, b.owner, g.targetProvID) {
				b.wait -= 4
			}
			if b.wait <= 0 {
				b.arrived, b.hasTarget = false, false
			}
			continue
		}
		if !b.hasTarget {
			g.pickTarget(b)
			continue
		}
		if g.owner[b.ty*w+b.tx] != b.owner {
			b.hasTarget = false
			continue
		}
		dx, dy := float64(b.tx)+0.5-b.x, float64(b.ty)+0.5-b.y
		d := math.Hypot(dx, dy)
		if d < 1 {
			b.arrived = true
			b.wait = ballStay + rand.IntN(240)
			continue
		}
		spd := ballSpeed
		if atWar {
			spd = ballWarSpd
		}
		b.x += dx / d * spd
		b.y += dy / d * spd
	}
	g.balls = alive
}

func (g *Game) drawBalls(screen *ebiten.Image) {
	size := math.Min(18, math.Max(7, 5*g.scale))
	sw, sh := float64(g.screenW), float64(g.screenH)

	for _, p := range g.deathPops {
		sx, sy := float32(g.offX+p.x*g.scale), float32(g.offY+p.y*g.scale)
		if sx < -20 || sy < -20 || sx > float32(sw)+20 || sy > float32(sh)+20 {
			continue
		}
		alpha := uint8(max(0, 230-p.age*13))
		spread := float32(p.age) * 0.7
		col := color.RGBA{255, 95, 75, alpha}
		vector.DrawFilledRect(screen, sx-spread-2, sy-spread-2, 3, 3, col, false)
		vector.DrawFilledRect(screen, sx+spread, sy-spread-2, 3, 3, col, false)
		vector.DrawFilledRect(screen, sx-spread-2, sy+spread, 3, 3, col, false)
		vector.DrawFilledRect(screen, sx+spread, sy+spread, 3, 3, col, false)
	}

	for _, b := range g.balls {
		sx, sy := g.offX+b.x*g.scale, g.offY+b.y*g.scale
		if sx < -size || sy < -size || sx > sw+size || sy > sh+size {
			continue
		}
		if !b.arrived {
			sy += math.Sin(float64(g.tick)/6+b.x) * size * 0.08
		}
		tex := g.countries[b.owner-1].tex
		tw, th := float64(tex.Bounds().Dx()), float64(tex.Bounds().Dy())
		op := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
		op.GeoM.Translate(-tw/2, -th/2)
		op.GeoM.Scale(size/tw, size/th)
		op.GeoM.Translate(sx, sy)
		screen.DrawImage(tex, op)

		if b.hp < 90 && b.hp > 0 {
			bw := float32(max(10.0, size))
			bx, by := float32(sx)-bw/2, float32(sy-size/2)-4
			vector.DrawFilledRect(screen, bx, by, bw, 2, color.RGBA{20, 20, 20, 200}, false)
			hpCol := color.RGBA{75, 200, 90, 230}
			if b.hp < 35 {
				hpCol = color.RGBA{230, 60, 60, 230}
			} else if b.hp < 65 {
				hpCol = color.RGBA{235, 185, 55, 230}
			}
			vector.DrawFilledRect(screen, bx, by, bw*float32(b.hp/100.0), 2, hpCol, false)
		}
	}
}