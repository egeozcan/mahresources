// What a page does to files before they are uploaded for an AI request: add up their sizes,
// and scale large pictures down where this browser can decode them. The server encodes every
// picture again anyway (at most 2048 px, JPEG), so nothing is lost that would have been sent.

/** The route takes 24 MiB in all; 256 KiB of it are left to the other fields. */
const MAX_UPLOAD_BYTES = 24 * 1024 * 1024 - 256 * 1024;
const LARGE_PICTURE_BYTES = 2 * 1024 * 1024;
const MAX_SIDE = 2048;

/** The sentence for the person when these files are too much for one request, or ''. */
export function tooLarge(files) {
    const total = files.reduce((sum, { file }) => sum + file.size, 0);
    if (total <= MAX_UPLOAD_BYTES) return '';
    return files.length > 1
        ? 'These files are too large: together more than 24 MB. Choose fewer or smaller ones.'
        : 'This file is too large: more than 24 MB. Choose a smaller one.';
}

/**
 * A large picture as a smaller JPEG, or the file as it is: when it is small, is no picture,
 * cannot be decoded here (HEIC outside Safari), or would not get smaller.
 *
 * Through an <img>, because a browser applies the EXIF orientation when it draws one, and
 * because it need not hold a 48-megapixel photo at full size to do so.
 */
export async function shrinkPicture(file) {
    if (file.size <= LARGE_PICTURE_BYTES || !file.type.startsWith('image/')) return file;
    const url = URL.createObjectURL(file);
    try {
        const image = new Image();
        image.src = url;
        await image.decode();
        const { naturalWidth, naturalHeight } = image;
        if (!naturalWidth || !naturalHeight) return file;
        const scale = Math.min(1, MAX_SIDE / Math.max(naturalWidth, naturalHeight));
        const canvas = document.createElement('canvas');
        canvas.width = Math.max(1, Math.round(naturalWidth * scale));
        canvas.height = Math.max(1, Math.round(naturalHeight * scale));
        const context = canvas.getContext('2d');
        // JPEG has no transparency: black writing on nothing would become black on black.
        context.fillStyle = '#fff';
        context.fillRect(0, 0, canvas.width, canvas.height);
        context.imageSmoothingQuality = 'high';
        context.drawImage(image, 0, 0, canvas.width, canvas.height);
        const smaller = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.9));
        if (!smaller || smaller.size >= file.size) return file;
        return new File([smaller], file.name, { type: 'image/jpeg', lastModified: file.lastModified });
    } catch {
        return file;
    } finally {
        URL.revokeObjectURL(url);
    }
}
