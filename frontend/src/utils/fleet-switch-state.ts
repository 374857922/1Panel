import { ref } from 'vue';

// Remove old route components before changing the globally selected node.
// The layout remains mounted so the node selector can complete navigation.
export const fleetPageSwitching = ref(false);
