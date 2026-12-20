package sections

type CommandState struct{}

func ComposeCommand(state CommandState) string {
	return "command"
}
