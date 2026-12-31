import { useId, useRef } from 'preact/hooks';
import { rebaseHubAssetURL } from '../app/config';
import { useStore } from '../app/context';
import type { ViewedImage } from '../domain/viewed-images';
import { Carousel } from './Carousel';
import { gallerySource, openMediaGallery } from './transcript-media';

export function ViewedImageCarousel({ images }: { images: ViewedImage[] }) {
  const store = useStore();
  const id = useId();
  const strip = useRef<HTMLUListElement>(null);
  return (
    <Carousel strip={strip} id={id} label="Images" count={images.length}>
      {images.map(({ tool, url }, index) => {
        const src = rebaseHubAssetURL(store.config, url);
        const name = `${tool.name} output`;
        return (
          <li class="attachment-chip is-image" key={`${tool.id}:${index}`}>
            <button
              class="att-preview"
              type="button"
              ref={(node) => gallerySource(node, src, 'image', name)}
              onClick={() => openMediaGallery(store, src, 'image')}
            >
              <img src={src} alt={name} loading="lazy" />
            </button>
          </li>
        );
      })}
    </Carousel>
  );
}
