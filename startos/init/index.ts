import { actions } from '../actions'
import { restoreInit } from '../backups'
import { dependencies } from '../dependencies'
import { setInterfaces } from '../interfaces'
import { sdk } from '../sdk'
import { versionGraph } from '../versions'
import { seedStore } from './seedStore'
import { watchAddresses } from './watchAddresses'
import { welcome } from './welcome'

export const init = sdk.setupInit(
  restoreInit,
  versionGraph,
  setInterfaces,
  actions,
  dependencies,
  // After setInterfaces, so the build port's binding exists to be read.
  seedStore,
  watchAddresses,
  welcome,
)

export const uninit = sdk.setupUninit(versionGraph)
