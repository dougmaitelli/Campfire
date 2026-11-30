package api

import (
	"campfire/internal/shared/validation"
	"io/fs"
	"strings"
	"unicode"

	"campfire/internal/shared/model"
)

// relativeDataPath translates the public server-data namespace into the Spark
// protocol's relative paths. Validate before any cleaning can hide traversal.
func relativeDataPath(value string) (string, error) {
	if len(value) > 1026 || strings.ContainsAny(value, "\\\x00") || strings.ContainsFunc(value, unicode.IsControl) {
		return "", model.FileProblem(model.FileInvalid, validation.New("Use a path within the server data directory."))
	}

	value = strings.Trim(value, "/")
	if value == "" {
		return ".", nil
	}

	if len(value) > 1024 || !fs.ValidPath(value) {
		return "", model.FileProblem(model.FileInvalid, validation.New("Use a path within the server data directory."))
	}

	return value, nil
}

func normalizeFileRequest(input *model.FileRequest) error {
	if input.Operation == model.FileOperationSearch && !input.ValidSearchQuery() {
		if input.SearchContents {
			return model.FileProblem(model.FileInvalid, validation.New("Enter a single line of search text (up to 255 bytes)."))
		}

		return model.FileProblem(model.FileInvalid, validation.New("Enter a filename or part of one (up to 255 bytes), not a path."))
	}

	var err error

	input.Path, err = relativeDataPath(input.Path)
	if err != nil {
		return err
	}

	if input.Destination != "" {
		input.Destination, err = relativeDataPath(input.Destination)
		if err != nil {
			return err
		}
	}

	for index, value := range input.Paths {
		input.Paths[index], err = relativeDataPath(value)
		if err != nil {
			return err
		}
	}

	return input.ValidateBrowse()
}

func publicDataPath(value string, directory bool) string {
	if value == "" || value == "." {
		return "/"
	}

	value = "/" + strings.Trim(value, "/")
	if directory {
		value += "/"
	}

	return value
}
