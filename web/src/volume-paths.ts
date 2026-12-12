import type { Volume } from './api';

export function defaultVolume(volumes: Volume[] | undefined) {
  return volumes?.find(volume => volume.locations.length > 0 &&
    (volume.id === 'volume1' || volume.label === '/volume1' || volume.label === 'volume1'));
}

export function activeVolumes(volumes: Volume[] | undefined): Volume[] {
  return (volumes ?? []).filter(volume => volume.locations.length > 0);
}

export function initialSelectedVolume(volumes: Volume[] | undefined): Volume | undefined {
  return defaultVolume(volumes) ?? activeVolumes(volumes)[0];
}

export function volumeLocation(volume: Volume, path: string) {
  const directory = path === '.' ? '' : path;
  for (const location of volume.locations) {
    if (!location.path || directory === location.path || directory.startsWith(location.path + '/')) {
      const inside = location.path ? directory.slice(location.path.length + 1) : directory;
      return {
        rootID: location.root_id,
        relative: [location.directory, inside].filter(Boolean).join('/') || '.',
      };
    }
  }
  return undefined;
}

export function volumeDirectories(volume: Volume, path: string) {
  const prefix = path === '.' ? '' : path + '/';
  return [...new Set(volume.locations.flatMap(location => {
    if (!location.path.startsWith(prefix)) return [];
    const name = location.path.slice(prefix.length).split('/')[0];
    return name ? [name] : [];
  }))];
}

export function volumePath(mount: string, directory: string) {
  if (!mount) return directory;
  return directory === '.' ? mount : mount + '/' + directory;
}
