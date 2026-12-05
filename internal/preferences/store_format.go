package preferences

import (
	"errors"
	"fmt"
	"os"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// CurrentStoreFormat is the store format this binary writes. Format 1 is
// every store written before 2.0, which carries no store.json.
const CurrentStoreFormat = 2

const minReadableStoreFormat = 1

const storeMarkerName = "store.json"

var errStoreFormatOutdated = errors.New(`preference store needs an upgrade; run "hunkyard preferences doctor" or "hunkyard update"`)

// StoreTooNewError reports a store written by a newer Hunkyard than this one.
type StoreTooNewError struct {
	Format    int
	WrittenBy string
}

func (e *StoreTooNewError) Error() string {
	return fmt.Sprintf(`This preference store was upgraded by Hunkyard %s (format %d). Run "hunkyard update".`, e.WrittenBy, e.Format)
}

type storeMarker struct {
	Format    int    `json:"format"`
	WrittenBy string `json:"written_by"`
}

// ReadableStoreFormats lists the store formats this binary reads.
func ReadableStoreFormats() []int {
	formats := []int{}
	for format := minReadableStoreFormat; format <= CurrentStoreFormat; format++ {
		formats = append(formats, format)
	}
	return formats
}

// StoreFormatAt reports the format of the store under root ("" for the
// default root), or 0 when there is no store yet.
func StoreFormatAt(root string) (int, error) {
	s, err := Open(Config{Root: root})
	if err != nil {
		return 0, err
	}
	_, markerErr := os.Lstat(s.dataPath(storeMarkerName))
	_, currentErr := os.Lstat(s.dataPath("current"))
	if os.IsNotExist(markerErr) && os.IsNotExist(currentErr) {
		return 0, nil
	}
	return s.loadStoreFormat()
}

func (s *Store) loadStoreFormat() (int, error) {
	data, err := os.ReadFile(s.dataPath(storeMarkerName))
	if os.IsNotExist(err) {
		if _, err := os.Lstat(s.dataPath("current")); err == nil {
			return 1, nil
		} else if !os.IsNotExist(err) {
			return 0, err
		}
		return CurrentStoreFormat, nil
	}
	if err != nil {
		return 0, err
	}
	var marker storeMarker
	if err := strictjson.Decode(data, &marker); err != nil || marker.Format < 1 {
		return 0, fmt.Errorf("invalid preference store marker %s", s.dataPath(storeMarkerName))
	}
	if marker.Format > CurrentStoreFormat {
		return 0, &StoreTooNewError{Format: marker.Format, WrittenBy: marker.WrittenBy}
	}
	return marker.Format, nil
}

func (s *Store) writeStoreFormat(format int) error {
	encoded, err := canonicalJSON(storeMarker{Format: format, WrittenBy: buildinfo.Version})
	if err != nil {
		return err
	}
	return atomicReplace(s.dataPath(storeMarkerName), append(encoded, '\n'))
}

// StoreDir is the preference store directory under root ("" for the
// default root).
func StoreDir(root string) (string, error) {
	s, err := Open(Config{Root: root})
	if err != nil {
		return "", err
	}
	return s.dataPath(), nil
}
