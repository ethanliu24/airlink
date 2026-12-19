package model

// import (
//     tea "charm.land/bubbletea/v2"
// )

type Model struct {
	key string // temp for basic rendering
}

func InitialModel() Model {
	return Model{key: ""}
}
