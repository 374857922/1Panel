import assert from 'node:assert/strict';
import test from 'node:test';
import { fleetNavigationGroups, isFleetDestination, matchesFleetSelection } from '../src/utils/fleet-navigation.ts';

test('native routes are unique and core settings cannot be entered through remote shortcuts', () => {
    const routes = fleetNavigationGroups.flatMap(group => group.entries.map(entry => entry.route));
    assert.equal(new Set(routes).size, routes.length);
    for (const route of routes) assert.equal(isFleetDestination(route, 'edge'), true);
    assert.equal(isFleetDestination('FleetManagement', 'edge'), false);
    assert.equal(isFleetDestination('FleetManagement', 'local'), true);
    for (const route of ['Safe','APIKeys','Panel','License','unknown']) assert.equal(isFleetDestination(route, 'edge'), false);
});

test('shortcut rejects stale, mismatched or unsupported node identity', () => {
    const node = { id:'node-a', name:'edge', state:'approved', connectivity:'online' };
    const health = { nodeId:'node-a', connectivity:'online', health:{ capabilities:['panel-proxy'] } };
    assert.equal(matchesFleetSelection('edge','node-a',node,health),true);
    for (const value of [{...node,id:'node-b'},{...node,name:'other'},{...node,state:'disabled'},{...node,connectivity:'stale'}]) {
        assert.equal(matchesFleetSelection('edge','node-a',value,health),false);
    }
    for (const value of [{...health,nodeId:'node-b'},{...health,connectivity:'unreachable'},{...health,health:{capabilities:['docker']}}]) {
        assert.equal(matchesFleetSelection('edge','node-a',node,value),false);
    }
});
