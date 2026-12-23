package transfer

func (c *Model) CancelFocused(page *PageState) UpdateResult {
	if !page.HasSend() {
		return UpdateResult{}
	}
	if page.Starting != nil {
		page.Starting.canceled = true
	} else if err := c.Node.CancelSend(page.TransferId); err != nil {
		return UpdateResult{Err: err}
	}
	*page = PageState{}
	return UpdateResult{Focus: FocusCommand}
}
