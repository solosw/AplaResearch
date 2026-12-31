// Use the transcript's existing disclosure and absolute message keys. A page of
// older history can be prepended without moving the user's expanded steps.
Transcript.computed.groups = function toolGroups() {
  const groups = []
  let group = null
  for (let i=0; i<this.messages.length; i++) {
    const message = this.messages[i]
    if (message.kind==='thought') continue
    if (message.kind!=='tool' || message.status!=='completed') {
      // Never hide an answer, permission request, failure or ongoing operation.
      group = null
      continue
    }
    if (!group) {
      group = {start:i, key:this.base+i, count:0}
    }
    group.count++
    // Fold interleaved reasoning with its tools, not unrelated trailing thoughts.
    for (let j=i; j>=group.start && !groups[j]; j--) groups[j] = group
  }
  return groups
}
