package api

import (
	"campfire/internal/shared/validation"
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
	Revision       string                    `json:"revision"`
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
		Data: body.Data, Revision: body.Revision, UploadID: body.UploadID, Offset: body.Offset, Size: body.Size,
		Compression: body.Compression, Extraction: body.Extraction,
	}
	if body.Mode != nil {
		cmd.Mode = *body.Mode
	}

	return cmd
}

func (a *API) fileLimits(w http.ResponseWriter, _ *http.Request) {
	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]int64{"max_upload_bytes": a.deployment.UploadLimit()})
}

func (a *API) serverFiles(w http.ResponseWriter, r *http.Request) {
	if a.deployment == nil {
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

		// Recursive 000 must be intentional, not the zero value of a missing field.
		if body.Recursive && (body.Operation != model.FileOperationChmod || body.Mode == nil || *body.Mode > 0777) {
			writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.recursive_permissions")))
			return
		}
	}

	input := body.command()

	if r.Method == http.MethodPost && !auditFileRequest(w, r, input.Operation) {
		return
	}

	if err := normalizeFileRequest(&input); err != nil {
		writeFileError(w, err)
		return
	}

	required := accessperm.File(input.Operation)
	if required == "" {
		writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.invalid")))
		return
	}

	if !a.requireServer(w, r, required) {
		return
	}

	if input.Operation == model.FileOperationCopy && !a.requireServer(w, r, accessperm.ServerFilesRead) {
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

	if r.Method == http.MethodPost {
		if input.Operation.IsArchive() {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
		}

		if !slices.Contains([]model.FileOperation{model.FileOperationList, model.FileOperationSearch, model.FileOperationDiskUsage, model.FileOperationChecksum, model.FileOperationArchiveBrowse, model.FileOperationRead, model.FileOperationWrite, model.FileOperationMkdir, model.FileOperationRename, model.FileOperationCopy, model.FileOperationDelete, model.FileOperationChmod, model.FileOperationStat, model.FileOperationReadChunk, model.FileOperationUploadBegin, model.FileOperationUploadChunk, model.FileOperationUploadCommit, model.FileOperationUploadCancel, model.FileOperationCompress, model.FileOperationExtract}, input.Operation) && !input.Operation.IsExtraction() && !input.Operation.IsCompression() {
			writeFileError(w, model.FileProblem(model.FileInvalid, validation.New("file.operation.invalid")))
			return
		}
	}

	result, err := a.deployment.Files(r.Context(), r.PathValue("id"), input)
	if err != nil {
		writeFileError(w, err)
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
	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	request := model.FileRequest{Operation: model.FileOperationStat, Path: r.URL.Query().Get("path")}
	if err := normalizeFileRequest(&request); err != nil {
		writeFileError(w, err)
		return
	}

	info, err := a.deployment.Files(r.Context(), r.PathValue("id"), request)
	if err != nil {
		writeFileError(w, err)
		return
	}

	if len(info.Entries) != 1 || info.Entries[0].Kind != model.FileKindFile || info.Size < 0 || info.Size > model.FileTransferLimit {
		writeFileError(w, model.FileProblem(model.FileLimitExceeded, validation.New("file.operation.upload_size")))
		return
	}

	request.Operation, request.Revision = model.FileOperationReadChunk, info.Revision
	// Fetch before sending headers so the first Spark error remains actionable.
	result, err := a.deployment.Files(r.Context(), r.PathValue("id"), request)
	if err != nil {
		writeFileError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(request.Path)}))
	w.Header().Set("Content-Length", fmt.Sprint(info.Size))
	w.Header().Set("Cache-Control", "no-store")

	for request.Offset < info.Size {
		principal, err := a.requestPrincipal(r)
		if err != nil {
			panic(http.ErrAbortHandler)
		}

		permissions, err := a.access.ServerPermissions(r.Context(), principal, r.PathValue("id"))
		if err != nil || !slices.Contains(permissions, accessperm.ServerView) || !slices.Contains(permissions, accessperm.ServerFilesRead) {
			panic(http.ErrAbortHandler)
		}

		if result.Revision != info.Revision || result.Size != info.Size || len(result.Data) == 0 || int64(len(result.Data)) > info.Size-request.Offset {
			panic(http.ErrAbortHandler)
		}

		if n, err := w.Write(result.Data); err != nil || n != len(result.Data) {
			return
		}

		request.Offset += int64(len(result.Data))
		if request.Offset < info.Size {
			result, err = a.deployment.Files(r.Context(), r.PathValue("id"), request)
			if err != nil {
				panic(http.ErrAbortHandler)
			}
		}
	}

	auditDownloadComplete(r)
}

func writeFileError(w http.ResponseWriter, err error) {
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
	case model.FileConflict, model.FileBusy, model.FileUnsupportedCapability:
		status = http.StatusConflict
	case model.FileLimitExceeded:
		status = http.StatusRequestEntityTooLarge
	}

	writeMessage(w, status, errorText{code: string(failure.Code), detail: failure, fallback: failure.Message}, nil)
}
