package sync

import "os"

const defaultSceneMode os.FileMode = 0o644

func defaultSceneJSON() ([]byte, error) {
	return formatJSON([]byte(`{"type":"excalidraw","version":2,"source":"excaly","elements":[],"appState":{"viewBackgroundColor":"#ffffff"},"files":{}}`))
}
