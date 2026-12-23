import { UploadError, type UploadedBlob } from "@muu/core/mail/write";

/**
 * Uploads one file, reporting progress.
 *
 * # Why XMLHttpRequest and not fetch
 *
 * `fetch` has no upload-progress event. The Streams-based workaround
 * (`ReadableStream` request bodies) requires HTTP/2, `duplex: "half"`, and is
 * unsupported in Safari — for an attachment of 20 MB on a slow link, a
 * progress bar is not a nicety, it is the difference between "working" and
 * "frozen". XHR reports `upload.onprogress` everywhere, so this one call uses
 * it and everything else in the app uses fetch.
 *
 * The Authorization header is attached explicitly for the same reason the
 * download path does it (see `JmapClient.downloadBlob`): a browser navigation
 * or ambient-credential request would trigger the native Basic dialog.
 */
export function uploadBlob(
  uploadUrl: string,
  authorization: string,
  file: File,
  options: {
    readonly onProgress?: (loaded: number, total: number) => void;
    readonly signal?: AbortSignal;
  } = {},
): Promise<UploadedBlob> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open("POST", uploadUrl, true);
    request.setRequestHeader("Authorization", authorization);
    // §6.1: "The Content-Type MUST be set to the media type of the file."
    request.setRequestHeader("Content-Type", file.type === "" ? "application/octet-stream" : file.type);
    request.setRequestHeader("Accept", "application/json");
    request.responseType = "json";

    if (options.onProgress !== undefined) {
      request.upload.onprogress = (event): void => {
        if (event.lengthComputable) options.onProgress?.(event.loaded, event.total);
      };
    }

    request.onload = (): void => {
      if (request.status >= 200 && request.status < 300) {
        const body = request.response as Partial<UploadedBlob> | null;
        if (body === null || typeof body.blobId !== "string") {
          reject(new Error("the upload response carried no blobId"));
          return;
        }
        resolve({
          blobId: body.blobId,
          type: typeof body.type === "string" ? body.type : "application/octet-stream",
          size: typeof body.size === "number" ? body.size : file.size,
        });
        return;
      }
      // The server answers RFC 7807 problem details; its `detail` is the
      // precise sentence we want the user to read (e.g. the maxSizeUpload
      // refusal), not a status code.
      const problem = request.response as { detail?: unknown } | null;
      const detail =
        problem !== null && typeof problem.detail === "string"
          ? problem.detail
          : `upload failed with status ${request.status}`;
      reject(new UploadError(detail, request.status));
    };

    request.onerror = (): void => {
      reject(new UploadError("the upload could not reach the server", 0));
    };
    request.onabort = (): void => {
      reject(new UploadError("the upload was canceled", 0));
    };

    options.signal?.addEventListener("abort", () => {
      request.abort();
    });

    request.send(file);
  });
}
