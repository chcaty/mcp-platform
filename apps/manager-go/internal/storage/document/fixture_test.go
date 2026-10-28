package document

type testItem struct {
	Name string `json:"name"`
}

type testDoc struct {
	Version int                 `json:"version"`
	Items   map[string]testItem `json:"items"`
}

func newTestDoc() testDoc {
	return testDoc{Version: 1, Items: map[string]testItem{}}
}
