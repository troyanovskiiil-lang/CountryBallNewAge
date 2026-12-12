package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	latTop         = 84.0  // top of map
	latBottom      = -58.0 // bottom of map (excluding Antarctica)
	dataDir        = "mapdata"
	dataURL        = "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/"
	borders1938URL = "https://raw.githubusercontent.com/aourednik/historical-basemaps/master/geojson/world_1938.geojson"
	admin1URL      = "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_10m_admin_1_states_provinces.geojson"
)

// straits narrower than 1 pixel - carved manually so ships can pass
var straits = [][]lonLat{
	{{29.15, 41.28}, {29.12, 41.22}, {29.07, 41.12}, {29.03, 41.06}, {28.99, 41.01}, {28.97, 40.96}}, // Bosporus
	{{26.10, 39.98}, {26.20, 40.03}, {26.38, 40.15}, {26.45, 40.21}, {26.68, 40.40}, {26.78, 40.45}}, // Dardanelles
	{{36.50, 45.50}, {36.53, 45.38}, {36.50, 45.25}, {36.52, 45.10}, {36.50, 45.00}},                 // Kerch Strait
}

type Admin1Feature struct {
	Name     string
	Adm0A3   string
	Iso31662 string
	Polys    [][][]lonLat
}

func mapHeight(width int) int {
	return int(math.Round(float64(width)*(latTop-latBottom)/360)) &^ 3
}

func project(p lonLat, w, h int) (float64, float64) {
	return (p[0] + 180) / 360 * float64(w), (latTop - p[1]) / (latTop - latBottom) * float64(h)
}

// fillRings fills a polygon with holes using the even-odd parity rule
func fillRings(terrain []uint8, w, h int, rings [][]lonLat, value uint8) {
	rows := map[int][]float64{}
	for _, ring := range rings {
		for i := range ring {
			ax, ay := project(ring[i], w, h)
			bx, by := project(ring[(i+1)%len(ring)], w, h)
			if ay > by {
				ax, ay, bx, by = bx, by, ax, ay
			}
			y0 := max(int(math.Ceil(ay-0.5)), 0)
			y1 := min(int(math.Ceil(by-0.5))-1, h-1)
			for y := y0; y <= y1; y++ {
				t := (float64(y) + 0.5 - ay) / (by - ay)
				rows[y] = append(rows[y], ax+t*(bx-ax))
			}
		}
	}
	for y, xs := range rows {
		slices.Sort(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			xa := max(int(math.Ceil(xs[i]-0.5)), 0)
			xb := min(int(math.Ceil(xs[i+1]-0.5))-1, w-1)
			for x := xa; x <= xb; x++ {
				terrain[y*w+x] = value
			}
		}
	}
}

// drawStrait draws an edge-connected line of water pixels
func drawStrait(terrain []uint8, w, h int, line []lonLat) {
	set := func(x, y int) {
		if x >= 0 && y >= 0 && x < w && y < h {
			terrain[y*w+x] = terrainWater
		}
	}
	for i := 0; i+1 < len(line); i++ {
		ax, ay := project(line[i], w, h)
		bx, by := project(line[i+1], w, h)
		steps := int(math.Max(math.Abs(bx-ax), math.Abs(by-ay))*4) + 1
		px, py := int(ax), int(ay)
		set(px, py)
		for s := 1; s <= steps; s++ {
			t := float64(s) / float64(steps)
			x, y := int(ax+(bx-ax)*t), int(ay+(by-ay)*t)
			if x != px && y != py {
				set(x, py)
			}
			set(x, y)
			px, py = x, y
		}
	}
}

func downloadURL(name, rawURL string) (string, error) {
	path := filepath.Join(dataDir, name)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	log.Printf("downloading %s ...", name)
	client := http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", name, resp.Status)
	}
	f, err := os.Create(path + ".tmp")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return path, os.Rename(path+".tmp", path)
}

func download(name string) (string, error) {
	return downloadURL(name, dataURL+name)
}

// loadPolygons reads GeoJSON: a list of polygons, each being a list of rings
func loadPolygons(path string) ([][][]lonLat, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fc struct {
		Features []struct {
			Geometry struct {
				Type        string
				Coordinates json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out [][][]lonLat
	for _, f := range fc.Features {
		switch f.Geometry.Type {
		case "Polygon":
			var p [][]lonLat
			if err := json.Unmarshal(f.Geometry.Coordinates, &p); err != nil {
				return nil, err
			}
			out = append(out, p)
		case "MultiPolygon":
			var mp [][][]lonLat
			if err := json.Unmarshal(f.Geometry.Coordinates, &mp); err != nil {
				return nil, err
			}
			out = append(out, mp...)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no polygons found", path)
	}
	return out, nil
}

// loadBorders1938 fetches and extracts 1938 country polygons from historical-basemaps
func loadBorders1938(nations []Nation) (map[string][][][]lonLat, error) {
	path, err := downloadURL("world_1938.geojson", borders1938URL)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fc struct {
		Features []struct {
			Properties struct {
				NAME     string `json:"NAME"`
				SUBJECTO string `json:"SUBJECTO"`
			} `json:"properties"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	aliasToName := make(map[string]string)
	for _, n := range nations {
		aliasToName[strings.ToLower(n.Name)] = n.Name
		for _, a := range n.Aliases {
			aliasToName[strings.ToLower(a)] = n.Name
		}
	}

	out := make(map[string][][][]lonLat)
	addGeom := func(nationName, geomType string, raw json.RawMessage) error {
		switch geomType {
		case "Polygon":
			var p [][]lonLat
			if err := json.Unmarshal(raw, &p); err != nil {
				return err
			}
			out[nationName] = append(out[nationName], p)
		case "MultiPolygon":
			var mp [][][]lonLat
			if err := json.Unmarshal(raw, &mp); err != nil {
				return err
			}
			out[nationName] = append(out[nationName], mp...)
		}
		return nil
	}

	for _, f := range fc.Features {
		key := strings.ToLower(strings.TrimSpace(f.Properties.NAME))
		if nationName, ok := aliasToName[key]; ok {
			if err := addGeom(nationName, f.Geometry.Type, f.Geometry.Coordinates); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range fc.Features {
		key := strings.ToLower(strings.TrimSpace(f.Properties.SUBJECTO))
		if nationName, ok := aliasToName[key]; ok && len(out[nationName]) == 0 {
			if err := addGeom(nationName, f.Geometry.Type, f.Geometry.Coordinates); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// loadAdmin1 fetches Natural Earth 10m admin-1 states/provinces/oblasts for selected adm0_a3 codes
func loadAdmin1(adm0Set map[string]bool) ([]Admin1Feature, error) {
	path, err := downloadURL("ne_10m_admin_1_states_provinces.geojson", admin1URL)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fc struct {
		Features []struct {
			Properties struct {
				Name     string `json:"name"`
				Adm0A3   string `json:"adm0_a3"`
				Iso31662 string `json:"iso_3166_2"`
			} `json:"properties"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	var out []Admin1Feature
	for _, f := range fc.Features {
		code := strings.ToUpper(strings.TrimSpace(f.Properties.Adm0A3))
		if !adm0Set[code] {
			continue
		}
		af := Admin1Feature{
			Name:     strings.TrimSpace(f.Properties.Name),
			Adm0A3:   code,
			Iso31662: strings.ToUpper(strings.TrimSpace(f.Properties.Iso31662)),
		}
		switch f.Geometry.Type {
		case "Polygon":
			var p [][]lonLat
			if err := json.Unmarshal(f.Geometry.Coordinates, &p); err != nil {
				return nil, err
			}
			af.Polys = [][][]lonLat{p}
		case "MultiPolygon":
			var mp [][][]lonLat
			if err := json.Unmarshal(f.Geometry.Coordinates, &mp); err != nil {
				return nil, err
			}
			af.Polys = mp
		default:
			continue
		}
		out = append(out, af)
	}
	return out, nil
}

func detailedTerrain(w, h int) ([]uint8, error) {
	terrain := make([]uint8, w*h)
	layers := []struct {
		file  string
		value uint8
	}{
		{"ne_10m_land.geojson", terrainLand},
		{"ne_10m_minor_islands.geojson", terrainLand},
		{"ne_10m_lakes.geojson", terrainWater},
	}
	for _, l := range layers {
		path, err := download(l.file)
		if err != nil {
			return nil, err
		}
		polys, err := loadPolygons(path)
		if err != nil {
			return nil, err
		}
		for _, p := range polys {
			fillRings(terrain, w, h, p, l.value)
		}
	}
	for _, s := range straits {
		drawStrait(terrain, w, h, s)
	}
	return terrain, nil
}

// roughTerrain - simple fallback map from worlddata.go when offline
func roughTerrain(w, h int) []uint8 {
	terrain := make([]uint8, w*h)
	for _, p := range landPolygons {
		fillRings(terrain, w, h, [][]lonLat{p}, terrainLand)
	}
	for _, p := range waterPolygons {
		fillRings(terrain, w, h, [][]lonLat{p}, terrainWater)
	}
	return terrain
}
