package mobile

import (
	"countryball/game"
	"github.com/hajimehoshi/ebiten/v2/mobile"
)

func init() {
	mobile.SetGame(game.NewGame())
}

func Dummy() {}
