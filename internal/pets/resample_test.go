package pets

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type renderCorpus struct {
	Cases []struct {
		Sheet       string   `json:"sheet"`
		Webp        string   `json:"webp"`
		State       string   `json:"state"`
		Scale       float64  `json:"scale"`
		UnicodeCols int      `json:"unicode_cols"`
		Cols        int      `json:"cols"`
		Count       int      `json:"count"`
		RawRGBA     []string `json:"raw_rgba"`
		ScaledSize  [][2]int `json:"scaled_size"`
		ScaledRGBA  []string `json:"scaled_rgba"`
		Unicode     []string `json:"unicode"`
		Text0       string   `json:"unicode_text0"`
	} `json:"cases"`
	Resize []struct {
		W, H   int
		Src    string `json:"src"`
		TW, TH int
		Out    string `json:"out"`
	} `json:"resize"`
	Detect []struct {
		Env  map[string]string `json:"env"`
		Mode string            `json:"mode"`
	} `json:"detect"`
}

func loadRenderCorpus(t *testing.T) renderCorpus {
	t.Helper()
	b, err := os.ReadFile("../../testdata/golden/pets_render.json")
	if err != nil {
		t.Fatal(err)
	}
	var c renderCorpus
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// Pillow 13 Image.resize(..., LANCZOS) on RGBA, recorded by scripts/gen_pets_render_corpus.py.
func TestResizeLanczosMatchesPillow(t *testing.T) {
	c := loadRenderCorpus(t)
	for i, r := range c.Resize {
		src, _ := hex.DecodeString(r.Src)
		got := ResizeLanczos(&RGBA{W: r.W, H: r.H, Pix: src}, r.TW, r.TH)
		if hex.EncodeToString(got.Pix) != r.Out {
			t.Errorf("case %d %dx%d -> %dx%d differs", i, r.W, r.H, r.TW, r.TH)
		}
	}
}
