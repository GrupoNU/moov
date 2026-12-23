/**
 * The bytes of a Blob. `Blob.arrayBuffer()` where the platform has it, and
 * `FileReader` where it does not (older webviews; jsdom) — the fallback
 * exists so the test environment exercises the same path as the browser.
 */
export function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  const withBuffer = blob as Blob & { arrayBuffer?: () => Promise<ArrayBuffer> };
  if (typeof withBuffer.arrayBuffer === "function") {
    return withBuffer.arrayBuffer().then((buffer) => new Uint8Array(buffer));
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      resolve(new Uint8Array(reader.result as ArrayBuffer));
    };
    reader.onerror = () => {
      reject(reader.error ?? new Error("blob read failed"));
    };
    reader.readAsArrayBuffer(blob);
  });
}
