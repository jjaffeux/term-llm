import { rebaseHubAssetURL } from '../app/config';
import { useStore } from '../app/context';
import type { ToolCall } from '../domain/types';
import {
  canMarkMedia,
  gallerySource,
  isMarkableMediaURL,
  mountToolImageMarkup,
  openMediaGallery,
} from './transcript-media';

export function ToolImages({
  tool,
  images = tool.images,
  label,
}: {
  tool: ToolCall;
  images?: string[];
  label?: string;
}) {
  const store = useStore();
  const canMark = canMarkMedia(store);
  if (!images?.length) return null;
  return (
    <div class="tool-legacy-images">
      {images.map((raw) => {
        const src = rebaseHubAssetURL(store.config, raw);
        const name = label || `${tool.name} output`;
        const markable = tool.status === 'done' && isMarkableMediaURL(src);
        return (
          <span
            class="frame-markup-media"
            key={src}
            ref={(node) => mountToolImageMarkup(store, node, name, canMark && markable)}
          >
            <button
              class="message-image-button"
              type="button"
              ref={(node) => gallerySource(node, src, 'image', name, markable)}
              onClick={() => openMediaGallery(store, src, 'image')}
            >
              <img src={src} alt={name} loading="lazy" />
            </button>
          </span>
        );
      })}
    </div>
  );
}
