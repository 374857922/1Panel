import type { FleetPairing } from '@/api/modules/fleet';

export function downloadFleetPairing(pairing: FleetPairing) {
    const url = URL.createObjectURL(new Blob([JSON.stringify(pairing, null, 2)], { type: 'application/json' }));
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = 'fleet-pairing-' + pairing.nodeId + '.json';
    anchor.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
