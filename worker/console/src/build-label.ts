// A replacement of an undistributed build. Keep the numeric updater order unchanged.
export function buildRevision(version: string, build: string) {
  return version === '0.3.1' && build === '4' ? 'R1' : ''
}
