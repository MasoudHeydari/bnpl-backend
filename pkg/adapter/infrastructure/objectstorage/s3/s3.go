// Package s3 implements core/objectstorage.Store on an S3-compatible service
// (Amazon S3, MinIO, Ceph RGW, ...).
//
// PutIfAbsent uses the S3 conditional write header If-None-Match: * so an
// existing key is never overwritten, even under concurrent writers.
package s3
