import { render } from 'preact';
import { useState } from 'preact/hooks';
import type { CodeView } from './diff-editor.js';
import { imageDetails, sizeText } from './diff-model.js';
import type { DiffLayout, ImageSide } from './diff-model.js';

// The image view shows one image, or the old and new images of a diff. Split puts the
// sides next to each other, and Unified puts the old side above the new side.
//
// An image shows only in an img element. There, an SVG file cannot run scripts or load
// other files. Each image fits in its side. A click on an image shows all images at
// their actual size, and the next click fits them again. A text side without an image
// shows its text as DOM text, never as HTML.
export function showImages(parent: HTMLElement, sides: ImageSide[], layout: DiffLayout): CodeView {
  render(<Images sides={sides} layout={layout} />, parent);
  return { destroy: () => render(null, parent) };
}

function Images({ sides, layout }: { sides: ImageSide[]; layout: DiffLayout }) {
  const [actual, setActual] = useState(false);
  return <div class={`image-view ${layout}${actual ? ' actual' : ''}`}>
    {sides.map(side => <Side key={side.label} side={side} actual={actual} toggle={() => setActual(value => !value)} />)}
  </div>;
}

function Side({ side, actual, toggle }: { side: ImageSide; actual: boolean; toggle(): void }) {
  const [size, setSize] = useState(side.url ? imageDetails(side) : side.text !== undefined ? `Text · ${sizeText(side.size)}` : '');
  const [failed, setFailed] = useState(false);
  return <figure class="image-side">
    <figcaption>
      {side.label && <span class="image-label">{side.label}</span>}
      <span class="image-details">{size}</span>
    </figcaption>
    {!side.url ? <>
      {side.note && <span class="image-note">{side.note}</span>}
      {side.text !== undefined && <pre class="image-text">{side.text}</pre>}
    </> : failed ? <span class="image-note">The browser cannot show this image.</span> :
      <button type="button" class="image-frame" aria-pressed={actual} onClick={toggle}
        title={actual ? 'Fit the image in the pane' : 'Show the image at actual size'}>
        <img alt={side.alt} onLoad={({ currentTarget }) => setSize(imageDetails(side, currentTarget.naturalWidth, currentTarget.naturalHeight))}
          onError={() => setFailed(true)} src={side.url} />
      </button>}
  </figure>;
}
