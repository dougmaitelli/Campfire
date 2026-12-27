package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"slices"
	"time"

	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// fileRequestInput is the browser contract, not the authenticated Spark command.
type fileRequestInput struct {
	Operation      model.FileOperation       `json:"operation"`
	Path           string                    `json:"path"`
	Paths          []string                  `json:"paths"`
	Destination    string                    `json:"destination"`
	ExpectedKind   model.FileKind            `json:"expected_kind"`
	Browse         *model.FileBrowseOptions  `json:"browse"`
	Query          string                    `json:"query"`
	SearchContents bool                      `json:"search_contents"`
	Recursive      bool                      `json:"recursive"`
	Mode           *uint32                   `json:"mode"`
	Data           []byte                    `json:"data"`
	Revision       json.RawMessage           `json:"revision"`
	UploadID       string                    `json:"upload_id"`
	Offset         int64                     `json:"offset"`
	Size           int64                     `json:"size"`
	Compression    *model.CompressionRequest `json:"compression"`
	Extraction     *model.ExtractionRequest  `json:"extraction"`
}

func (body fileRequestInput) command() model.FileRequest {
	cmd := model.FileRequest{
		Operation: body.Operation, Path: body.Path, Paths: body.Paths, Destination: body.Destination,
		ExpectedKind: body.ExpectedKind, Browse: body.Browse,
		Query: body.Query, SearchContents: body.SearchContents, Recursive: body.Recursive,
		Data: body.Data, UploadID: body.UploadID, Offset: body.Offset, Size: body.Size,
		Compression: body.Compression, Extraction: body.Extraction,
	}
	if body.Mode != nil {
		cmd.Mode = *body.Mode
	}

	return cmd
}

// "absent" is Spark's create-only sentinel, never a matching entity tag.
func fileWriteRevision(r *http.Request) (string, bool) {
	revision, ok := ifMatchRevision(r)
	if !ok || revision == "absent" {
		return "", false
	}

	if tags := r.Header.Values("If-None-Match"); len(tags) != 0 {
		return "absent", revision == "" && len(tags) == 1 && tags[0] == "*"
	}

	return revision, true
}

func (a *API) fileLimits(w http.ResponseWriter, _ *http.Request) {
	if a.lifecycle == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]int64{"max_upload_bytes": a.lifecycle.UploadLimit()})
}

func (a *API) serverFiles(w http.ResponseWriter, r *http.Request) {
	if a.lifecycle == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	body := fileRequestInput{Operation: model.FileOperationList, Path: r.URL.Query().Get("path")}
	if body.Path == "" {
		body.Path = "."
	}

	if r.Method == http.MethodPost {
		if !decodeRequest(w, r, &body, 2<<20) {
			return
		}

		if !auditFileRequest(w, r, body.Operation) {
			return
		}

		// Recursive 000 must be intentional, not the zero value of a missing field.
		if body.Recursive && (body.Operation != model.FileOperationChmod || body.Mode == nil || *body.Mode > 0777) {
			writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.recursive_permissions")))
			return
		}
	}

	input := body.command()

	write := input.Operation == model.FileOperationWrite || input.Operation == model.FileOperationUploadBegin
	if write {
		revision, ok := fileWriteRevision(r)
		// Never silently turn an old client's conditional write into a blind overwrite.
		if !ok || body.Revision != nil {
			writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.precondition")))
			return
		}

		input.Revision = revision
	} else if body.Revision != nil && json.Unmarshal(body.Revision, &input.Revision) != nil {
		writeMessage(w, http.StatusBadRequest, invalidJSON, nil)
		return
	}

	if err := normalizeFileRequest(&input); err != nil {
		writeFileError(w, err)
		return
	}

	policy := accessperm.FileAccess(input.Operation)
	if policy.Grant == "" || r.Method == http.MethodPost && !policy.PublicPOST {
		writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.invalid")))
		return
	}

	if !a.requireServer(w, r, policy.Grant) {
		return
	}

	if policy.AdditionalGrant != "" && !a.requireServer(w, r, policy.AdditionalGrant) {
		return
	}

	if input.Operation.IsCompression() {
		p := currentUser(r)
		input.CompressionOwner = fmt.Sprintf("%d:%d:%d", p.UserID, p.APITokenID, p.CredentialVersion)
	}

	if input.Operation.IsExtraction() {
		p := currentUser(r)
		input.ExtractionOwner = fmt.Sprintf("%d:%d:%d", p.UserID, p.APITokenID, p.CredentialVersion)
	}

	if r.Method == http.MethodPost && input.Operation.IsArchive() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	}

	result, err := a.lifecycle.Files(r.Context(), r.PathValue("id"), input)
	if err != nil {
		writeFileOperationError(w, err, write && input.Revision != "")
		return
	}

	w.Header().Set("Cache-Control", "no-store")

	if result.Path == "" {
		result.Path = input.Path
	}

	result.Path = publicDataPath(result.Path, input.Operation == model.FileOperationDiskUsage || input.Operation == model.FileOperationList || input.Operation == model.FileOperationSearch || input.Operation == model.FileOperationMkdir || input.Operation == model.FileOperationExtract || input.Operation.IsExtraction())
	writeJSON(w, http.StatusOK, result)
}

func (a *API) downloadFile(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Minute))
	if a.lifecycle == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	request := model.FileRequest{Operation: model.FileOperationStat, Path: r.URL.Query().Get("path")}
	if err := normalizeFileRequest(&request); err != nil {
		writeFileError(w, err)
		return
	}

	info, err := a.lifecycle.Files(r.Context(), r.PathValue("id"), request)
	if err != nil {
		writeFileError(w, err)
		return
	}

	if !info.ValidDownloadStat() {
		writeFileError(w, model.FileProblem(model.FileLimitExceeded, validation.New("file.operation.upload_size")))
		return
	}

	request.Operation, request.Revision = model.FileOperationReadChunk, info.Revision
	for {
		result, err := a.lifecycle.Files(r.Context(), r.PathValue("id"), request)
		if err != nil {
			if request.Offset == 0 {
				writeFileError(w, err)
				return
			}

			panic(http.ErrAbortHandler)
		}

		if !result.ValidReadChunk(&request, info.Size) {
			panic(http.ErrAbortHandler)
		}

		if request.Offset == 0 {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(request.Path)}))
			w.Header().Set("Content-Length", fmt.Sprint(info.Size))
			w.Header().Set("Cache-Control", "no-store")
		}

		principal, err := a.requestPrincipal(r)
		if err != nil {
			panic(http.ErrAbortHandler)
		}

		permissions, err := a.access.ServerPermissions(r.Context(), principal, r.PathValue("id"))
		if err != nil || !slices.Contains(permissions, accessperm.ServerView) || !slices.Contains(permissions, accessperm.ServerFilesRead) {
			panic(http.ErrAbortHandler)
		}

		if n, err := w.Write(result.Data); err != nil || n != len(result.Data) {
			return
		}

		request.Offset += int64(len(result.Data))
		if request.Offset == info.Size {
			break
		}
	}

	auditDownloadComplete(r)
}

func writeFileError(w http.ResponseWriter, err error) {
	writeFileOperationError(w, err, false)
}

func writeFileOperationError(w http.ResponseWriter, err error, conditional bool) {
	var failure *model.FileError
	if !errors.As(err, &failure) {
		writeError(w, err)
		return
	}

	status := http.StatusBadGateway

	switch failure.Code {
	case model.FileInvalid:
		status = http.StatusBadRequest
	case model.FileNotFound:
		status = http.StatusNotFound
	case model.FileConflict:
		status = http.StatusConflict
		if conditional {
			status = http.StatusPreconditionFailed
		}
	case model.FileBusy, model.FileUnsupportedCapability:
		status = http.StatusConflict
	case model.FileLimitExceeded:
		status = http.StatusRequestEntityTooLarge
	}

	writeMessage(w, status, errorText{code: string(failure.Code), detail: failure, fallback: failure.Message}, nil)
}
