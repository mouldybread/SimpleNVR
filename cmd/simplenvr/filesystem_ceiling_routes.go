package main

const filesystemCeilingPath="/api/storage/ceiling"

// The ceiling route serves GET (read) and POST (change). Registering it as a tracked
// mutation makes the shutdown gate wait for an in-flight save, and registering it as
// read-write lets the auth layer accept its GET as well as its POST.
func init() {
 mutationPaths[filesystemCeilingPath]=true
 readWriteMutationPaths[filesystemCeilingPath]=true
}
