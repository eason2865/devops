#!/usr/bin/env python3
"""Archive a verified build ZIP to S3 or verify and export an existing copy."""
import argparse
import hashlib
import os
from pathlib import Path

from checked_artifact import checked, credential


def storage():
    import boto3
    from botocore.config import Config

    port = int(os.environ.get('DEVOPS_S3_PORT', '18333'))
    return boto3.client('s3', endpoint_url=f'http://127.0.0.1:{port}', region_name='us-east-1',
                        aws_access_key_id=credential('s3-access'),
                        aws_secret_access_key=credential('s3-secret'),
                        config=Config(signature_version='s3v4', s3={'addressing_style': 'path'},
                                      proxies={}, connect_timeout=5, read_timeout=15,
                                      retries={'max_attempts': 2}))


def archive(artifact, restore=None):
    from botocore.exceptions import ClientError

    client = storage()
    target = dict(Bucket='devops-artifacts', Key=artifact.key)
    if restore is None:
        try:
            client.put_object(**target, Body=artifact.data, ContentType='application/zip',
                              IfNoneMatch='*', Metadata={'sha256': artifact.digest})
        except ClientError as err:
            if err.response['ResponseMetadata']['HTTPStatusCode'] != 412:
                raise
    result = client.get_object(**target)
    with result['Body'] as body:
        data = body.read(len(artifact.data) + 1)
    if len(data) != len(artifact.data) or hashlib.sha256(data).hexdigest() != artifact.digest:
        raise ValueError('Stored artifact verification failed')
    if restore is not None:
        with restore.open('xb') as output:
            output.write(data)
    location = 's3://' + target['Bucket'] + '/' + artifact.key
    print('Verified', location)
    return location


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('run', type=int)
    parser.add_argument('--restore', type=Path, help='Write a verified S3 copy to a new file')
    args = parser.parse_args()
    os.umask(0o077)
    archive(checked(args.project, args.run), args.restore)


if __name__ == '__main__':
    main()
