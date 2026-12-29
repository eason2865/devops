import { CompactEncrypt, importSPKI } from 'jose'
import { request } from './api'

type KubeConfig = {
  contexts: { name: string; context: { cluster: string; user: string } }[]
  clusters: { name: string; cluster: Record<string, unknown> }[]
  users: { name: string; user: Record<string, unknown> }[]
}

function unique<T extends { name: string }>(list: T[], name: string) {
  const matches = list.filter((item) => item.name === name)
  if (!name || matches.length !== 1) throw Error()
  return matches[0]
}
function decode(value: unknown) {
  if (typeof value !== 'string' || !value.length) throw Error()
  return Uint8Array.from(atob(value), (c) => c.charCodeAt(0))
}

// Reconstruct only the selected credentials. Never forward a whole multi-user file.
export async function sealConfig(data: KubeConfig, context: string, project: string) {
  const selected = unique(data.contexts, context).context
  const cluster = unique(data.clusters, selected.cluster).cluster
  const user = unique(data.users, selected.user).user
  if (typeof cluster.server !== 'string') throw Error()
  const endpoint = new URL(cluster.server)
  if (
    endpoint.protocol !== 'https:' ||
    endpoint.origin !== cluster.server.replace(/\/$/, '') ||
    Object.keys(cluster).some(
      (k) => !['server', 'certificate-authority-data', 'extensions'].includes(k),
    )
  )
    throw Error()
  const certificate = cluster['certificate-authority-data']
  const digest = await crypto.subtle.digest('SHA-256', decode(certificate))
  const ca = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join(
    '',
  )
  const auth: Record<string, unknown> = {}
  if (
    typeof user.token === 'string' &&
    /^\S+$/.test(user.token) &&
    Object.keys(user).length === 1
  ) {
    auth.token = user.token
  } else {
    if (Object.keys(user).length !== 2) throw Error()
    for (const key of ['client-certificate-data', 'client-key-data']) {
      decode(user[key])
      auth[key] = user[key]
    }
  }
  const { public_key, kid } = await request<{ public_key: string; kid: string }>(
    '/projects/' + project + '/resources/kubeconfig_key',
  )
  const key = await importSPKI(public_key, 'RSA-OAEP-256')
  const payload = new TextEncoder().encode(JSON.stringify({ certificate, auth }))
  const sealed = await new CompactEncrypt(payload)
    .setProtectedHeader({
      alg: 'RSA-OAEP-256',
      enc: 'A256GCM',
      kid,
      project,
      context,
      server: endpoint.origin,
      ca,
    })
    .encrypt(key)
  if (sealed.length > 60000) throw new RangeError()
  return { sealed, server: endpoint.origin, ca }
}
