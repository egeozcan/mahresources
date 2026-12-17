import { execFileSync } from 'child_process';

function onPath(binary: string): boolean {
  try {
    execFileSync(process.platform === 'win32' ? 'where' : 'which', [binary], { stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
}

/** The test server finds ffmpeg on PATH, so cover-art assertions need it here too. */
export function hasFfmpeg(): boolean {
  return onPath('ffmpeg');
}
