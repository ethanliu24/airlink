package sections

type PageState struct{}

func ViewPage(state *PageState) string {
	return "page"
}
