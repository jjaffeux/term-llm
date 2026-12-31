import type { ViewedImage } from '../domain/viewed-images';
import { lazyComponent } from './lazyComponent';
import { ToolImages } from './ToolImages';

interface ViewedImagesProps {
  images: ViewedImage[];
}

function LargeImages({ images }: ViewedImagesProps) {
  return (
    <>
      {images.map(({ tool, url }, index) => (
        <ToolImages key={`${tool.id}:${index}`} tool={tool} images={[url]} />
      ))}
    </>
  );
}

const Thumbnails = lazyComponent<ViewedImagesProps>(
  () =>
    import('./ViewedImageCarousel')
      .then((module) => module.ViewedImageCarousel)
      .catch(() => LargeImages),
  <div class="tool-viewed-images-pending" />,
);

export function ViewedImages({ images }: ViewedImagesProps) {
  if (!images.length) return null;
  const Images = images.length === 1 ? LargeImages : Thumbnails;
  return (
    <div class="tool-viewed-images">
      <Images images={images} />
    </div>
  );
}
