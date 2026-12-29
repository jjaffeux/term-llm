import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { useStore } from '../app/context';

/** The transfer of a drag that carries files; null for text and link drags. */
const fileTransfer = (event: DragEvent) =>
  event.dataTransfer?.types.includes('Files') ? event.dataTransfer : null;

/** The chat column. Files dropped anywhere on it attach to the composer's draft. */
export function ChatPane({ children }: { children: ComponentChildren }) {
  const store = useStore();
  const [dragging, setDragging] = useState(false);
  const canAttach = store.composer.attachmentsAllowed.value;
  const trackFiles = (event: DragEvent) => {
    const transfer = fileTransfer(event);
    if (!transfer) return;
    // Claim the drag even when attaching is off, or the browser opens the file.
    event.preventDefault();
    transfer.dropEffect = canAttach ? 'copy' : 'none';
    setDragging(true);
  };
  return (
    <main
      class="main"
      id="appMain"
      onDragEnter={trackFiles}
      onDragOver={trackFiles}
      onDrop={(event) => {
        setDragging(false);
        const transfer = fileTransfer(event);
        if (!transfer) return;
        event.preventDefault();
        store.addAttachments(transfer.files);
      }}
    >
      {children}
      {dragging && canAttach && (
        <div
          class="drop-overlay"
          role="status"
          // The overlay covers the whole chat, so leaving it means leaving the chat.
          onDragLeave={() => setDragging(false)}
          // Browsers send no pointer moves during a drag. If one arrives, the drag
          // is over and we missed its end, so hide the overlay.
          onPointerMove={() => setDragging(false)}
        >
          <span class="drop-overlay-label">Drop files here</span>
        </div>
      )}
    </main>
  );
}
